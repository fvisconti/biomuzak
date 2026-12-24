package storage

import (
	"context"
	"fmt"
	"io"
	"log"

	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"
	"github.com/minio/minio-go/v7/pkg/tags"
)

// ReadSeekCloser combines io.ReadSeeker and io.Closer
type ReadSeekCloser interface {
	io.ReadSeeker
	io.Closer
}

// StorageService defines the interface for object storage operations
type StorageService interface {
	UploadFile(ctx context.Context, objectName string, reader io.Reader, objectSize int64, contentType string) error
	GetFileStream(ctx context.Context, objectName string) (ReadSeekCloser, error)
	// Reference reports whether absPath is an existing library file that can
	// be used in place (returned as an object name, without copying). Backends
	// that cannot reference external files return ok=false and the caller
	// falls back to uploading a copy.
	Reference(ctx context.Context, absPath string) (name string, ok bool, err error)
	DeleteObject(ctx context.Context, objectName string) error
	// TagObject replaces the object's user tags (E4: genre/artist). Tags are
	// informational metadata; callers treat failures as non-fatal.
	TagObject(ctx context.Context, objectName string, tags map[string]string) error
	// GetObjectTags returns the object's current user tags as a map.
	GetObjectTags(ctx context.Context, objectName string) (map[string]string, error)
}

// MinIOStorage implements StorageService using MinIO
type MinIOStorage struct {
	Client *minio.Client
	Bucket string
}

// NewMinIOStorage creates a new MinIOStorage instance
func NewMinIOStorage(endpoint, accessKey, secretKey, bucket string, useSSL bool) (*MinIOStorage, error) {
	// Initialize minio client object.
	minioClient, err := minio.New(endpoint, &minio.Options{
		Creds:  credentials.NewStaticV4(accessKey, secretKey, ""),
		Secure: useSSL,
	})
	if err != nil {
		return nil, fmt.Errorf("failed to create minio client: %w", err)
	}

	// Check if bucket exists, create if not (although createbuckets service should handle this)
	ctx := context.Background()
	exists, err := minioClient.BucketExists(ctx, bucket)
	if err != nil {
		log.Printf("Warning: Failed to check if bucket exists: %v", err)
	} else if !exists {
		log.Printf("Bucket %s does not exist, attempting to create...", bucket)
		err = minioClient.MakeBucket(ctx, bucket, minio.MakeBucketOptions{})
		if err != nil {
			return nil, fmt.Errorf("failed to create bucket %s: %w", bucket, err)
		}
		// Set policy to public read for simplicity in development (optional)
		policy := `{"Version": "2012-10-17","Statement": [{"Action": ["s3:GetObject"],"Effect": "Allow","Principal": {"AWS": ["*"]},"Resource": ["arn:aws:s3:::` + bucket + `/*"],"Sid": ""}]}`
		err = minioClient.SetBucketPolicy(ctx, bucket, policy)
		if err != nil {
			log.Printf("Warning: Failed to set bucket policy: %v", err)
		}
	}

	return &MinIOStorage{
		Client: minioClient,
		Bucket: bucket,
	}, nil
}

// UploadFile uploads a file to the configured bucket
func (s *MinIOStorage) UploadFile(ctx context.Context, objectName string, reader io.Reader, objectSize int64, contentType string) error {
	_, err := s.Client.PutObject(ctx, s.Bucket, objectName, reader, objectSize, minio.PutObjectOptions{
		ContentType: contentType,
	})
	if err != nil {
		return fmt.Errorf("failed to upload file to minio: %w", err)
	}
	return nil
}

// GetFileStream retrieves a file as a stream
func (s *MinIOStorage) GetFileStream(ctx context.Context, objectName string) (ReadSeekCloser, error) {
	obj, err := s.Client.GetObject(ctx, s.Bucket, objectName, minio.GetObjectOptions{})
	if err != nil {
		return nil, fmt.Errorf("failed to get object from minio: %w", err)
	}
	return obj, nil
}

// Reference is not supported by object storage: files live only in the
// bucket, so an external file must be uploaded (copied) first.
func (s *MinIOStorage) Reference(_ context.Context, _ string) (string, bool, error) {
	return "", false, nil
}

// DeleteObject removes an object from the bucket.
func (s *MinIOStorage) DeleteObject(ctx context.Context, objectName string) error {
	if err := s.Client.RemoveObject(ctx, s.Bucket, objectName, minio.RemoveObjectOptions{}); err != nil {
		return fmt.Errorf("failed to delete object %s: %w", objectName, err)
	}
	return nil
}

// TagObject replaces the object's user tags. Used for the E4 genre/artist
// object metadata.
func (s *MinIOStorage) TagObject(ctx context.Context, objectName string, tagMap map[string]string) error {
	otags, err := tags.NewTags(tagMap, true)
	if err != nil {
		return fmt.Errorf("failed to build tags for object %s: %w", objectName, err)
	}
	if err := s.Client.PutObjectTagging(ctx, s.Bucket, objectName, otags, minio.PutObjectTaggingOptions{}); err != nil {
		return fmt.Errorf("failed to tag object %s: %w", objectName, err)
	}
	return nil
}

// GetObjectTags returns the object's user tags as a map.
func (s *MinIOStorage) GetObjectTags(ctx context.Context, objectName string) (map[string]string, error) {
	otags, err := s.Client.GetObjectTagging(ctx, s.Bucket, objectName, minio.GetObjectTaggingOptions{})
	if err != nil {
		return nil, fmt.Errorf("failed to get tags for object %s: %w", objectName, err)
	}
	return otags.ToMap(), nil
}
