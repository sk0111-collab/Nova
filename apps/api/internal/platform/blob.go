package platform

import (
	"context"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/s3"

	"github.com/nova/nova/apps/api/internal/config"
)

// s3Region is fixed for the local MinIO stub; object keys are account-scoped
// and the region has no security meaning here.
const s3Region = "us-east-1"

// Blob is the storage boundary used by modules (Section 5.1, L5). The media
// module never sees SDK types, so tests can supply an in-memory fake.
type Blob interface {
	PresignPut(ctx context.Context, key string, ttl time.Duration) (string, error)
	PresignGet(ctx context.Context, key string, ttl time.Duration) (string, error)
	Size(ctx context.Context, key string) (int64, error)
	Delete(ctx context.Context, key string) error
}

// S3Blob is the MinIO/S3 adapter. It issues only presigned URLs or metadata
// calls; the server never receives media keys or plaintext bytes.
type S3Blob struct {
	client        *s3.Client
	presigner     *s3.PresignClient
	privateBucket string
	publicBucket  string
	endpoint      string
}

// NewS3Blob builds a path-style S3 client pointed at cfg.Endpoint so the same
// code works against MinIO in development and S3 in later phases.
func NewS3Blob(cfg config.S3) (*S3Blob, error) {
	if cfg.Endpoint == "" || cfg.PrivateBucket == "" {
		return nil, fmt.Errorf("S3 endpoint and private bucket are required")
	}
	client := s3.NewFromConfig(aws.Config{
		Region:      s3Region,
		Credentials: credentials.NewStaticCredentialsProvider(cfg.AccessKey, cfg.SecretKey, ""),
	}, func(o *s3.Options) {
		o.BaseEndpoint = aws.String(cfg.Endpoint)
		o.UsePathStyle = true
	})
	return &S3Blob{
		client:        client,
		presigner:     s3.NewPresignClient(client),
		privateBucket: cfg.PrivateBucket,
		publicBucket:  cfg.PublicBucket,
		endpoint:      strings.TrimRight(cfg.Endpoint, "/"),
	}, nil
}

// PresignPut returns a short-lived PUT URL for a private object.
func (b *S3Blob) PresignPut(ctx context.Context, key string, ttl time.Duration) (string, error) {
	request, err := b.presigner.PresignPutObject(ctx, &s3.PutObjectInput{
		Bucket: aws.String(b.privateBucket),
		Key:    aws.String(key),
	}, s3.WithPresignExpires(ttl))
	if err != nil {
		return "", fmt.Errorf("presign PUT %s: %w", key, err)
	}
	return request.URL, nil
}

// PresignGet returns a short-lived GET URL for a private object.
func (b *S3Blob) PresignGet(ctx context.Context, key string, ttl time.Duration) (string, error) {
	request, err := b.presigner.PresignGetObject(ctx, &s3.GetObjectInput{
		Bucket: aws.String(b.privateBucket),
		Key:    aws.String(key),
	}, s3.WithPresignExpires(ttl))
	if err != nil {
		return "", fmt.Errorf("presign GET %s: %w", key, err)
	}
	return request.URL, nil
}

// Size reads the stored object size without fetching its bytes.
func (b *S3Blob) Size(ctx context.Context, key string) (int64, error) {
	result, err := b.client.HeadObject(ctx, &s3.HeadObjectInput{
		Bucket: aws.String(b.privateBucket),
		Key:    aws.String(key),
	})
	if err != nil {
		return 0, fmt.Errorf("stat object %s: %w", key, err)
	}
	if result.ContentLength == nil {
		return 0, fmt.Errorf("stat object %s: missing content length", key)
	}
	return *result.ContentLength, nil
}

// Delete removes an object. S3/MinIO delete is idempotent, which keeps the
// attachment expiry job safe to retry.
func (b *S3Blob) Delete(ctx context.Context, key string) error {
	_, err := b.client.DeleteObject(ctx, &s3.DeleteObjectInput{
		Bucket: aws.String(b.privateBucket),
		Key:    aws.String(key),
	})
	if err != nil {
		return fmt.Errorf("delete object %s: %w", key, err)
	}
	return nil
}

// PresignPublicPut returns a PUT URL for the public bucket. ContentType is
// signed so the object metadata recorded by MinIO matches the declared type.
func (b *S3Blob) PresignPublicPut(ctx context.Context, key, contentType string, ttl time.Duration) (string, error) {
	if b.publicBucket == "" {
		return "", fmt.Errorf("public bucket is not configured")
	}
	request, err := b.presigner.PresignPutObject(ctx, &s3.PutObjectInput{
		Bucket:      aws.String(b.publicBucket),
		Key:         aws.String(key),
		ContentType: aws.String(contentType),
	}, s3.WithPresignExpires(ttl))
	if err != nil {
		return "", fmt.Errorf("presign public PUT %s: %w", key, err)
	}
	return request.URL, nil
}

// PublicObject reads metadata for a public-bucket object without fetching bytes.
func (b *S3Blob) PublicObject(ctx context.Context, key string) (string, int64, error) {
	if b.publicBucket == "" {
		return "", 0, fmt.Errorf("public bucket is not configured")
	}
	result, err := b.client.HeadObject(ctx, &s3.HeadObjectInput{
		Bucket: aws.String(b.publicBucket),
		Key:    aws.String(key),
	})
	if err != nil {
		return "", 0, fmt.Errorf("stat public object %s: %w", key, err)
	}
	contentType := ""
	if result.ContentType != nil {
		contentType = *result.ContentType
	}
	var size int64
	if result.ContentLength != nil {
		size = *result.ContentLength
	}
	return contentType, size, nil
}

// PublicReadPrefix reads at most limit bytes from the start of a public-bucket
// object. The bounded GET keeps magic-byte checks cheap: the server never
// downloads a whole upload just to inspect its header.
func (b *S3Blob) PublicReadPrefix(ctx context.Context, key string, limit int64) ([]byte, error) {
	if b.publicBucket == "" {
		return nil, fmt.Errorf("public bucket is not configured")
	}
	if limit <= 0 {
		return nil, fmt.Errorf("prefix limit must be positive")
	}
	result, err := b.client.GetObject(ctx, &s3.GetObjectInput{
		Bucket: aws.String(b.publicBucket),
		Key:    aws.String(key),
		Range:  aws.String(fmt.Sprintf("bytes=0-%d", limit-1)),
	})
	if err != nil {
		return nil, fmt.Errorf("read public object prefix %s: %w", key, err)
	}
	defer func() { _ = result.Body.Close() }()

	prefix, err := io.ReadAll(io.LimitReader(result.Body, limit))
	if err != nil {
		return nil, fmt.Errorf("read public object prefix %s: %w", key, err)
	}
	return prefix, nil
}

// PublicURL is the stable path-style URL for a public-bucket object. The CSP
// allows this bucket origin directly in img-src (Section 9.7).
func (b *S3Blob) PublicURL(key string) string {
	if b.endpoint == "" || b.publicBucket == "" || key == "" {
		return ""
	}
	return b.endpoint + "/" + b.publicBucket + "/" + key
}
