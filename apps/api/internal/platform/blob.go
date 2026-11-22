package platform

import (
	"context"
	"fmt"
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
