//go:build integration

package users_test

import (
	"context"
	"fmt"
	"time"
)

type fakeAvatarObject struct {
	contentType string
	size        int64
}

type fakeAvatarBlob struct {
	objects map[string]fakeAvatarObject
}

func newFakeAvatarBlob() *fakeAvatarBlob {
	return &fakeAvatarBlob{objects: make(map[string]fakeAvatarObject)}
}

func (f *fakeAvatarBlob) PresignPublicPut(_ context.Context, key, contentType string, _ time.Duration) (string, error) {
	f.objects[key] = fakeAvatarObject{contentType: contentType, size: 1}
	return "https://storage.test/" + key, nil
}

func (f *fakeAvatarBlob) PublicObject(_ context.Context, key string) (string, int64, error) {
	object, ok := f.objects[key]
	if !ok {
		return "", 0, fmt.Errorf("object not found: %s", key)
	}
	return object.contentType, object.size, nil
}

func (f *fakeAvatarBlob) PublicURL(key string) string {
	return "https://storage.test/" + key
}
