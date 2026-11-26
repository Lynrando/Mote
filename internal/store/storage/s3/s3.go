package s3

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/feature/s3/manager"
	awss3 "github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
	"github.com/aws/smithy-go"

	"github.com/Lynrando/Mote/internal/store/storage"
)

// Config configures an S3-compatible storage backend (AWS S3, Cloudflare R2, MinIO, Aliyun OSS).
type Config struct {
	ID             string
	Endpoint       string
	Bucket         string
	Region         string
	AccessKey      string
	SecretKey      string
	ForcePathStyle bool
	Prefix         string
	ReadOnly       bool
	HealthCacheTTL time.Duration
}

// ClientAPI captures the minimal S3 operations used by Store, enabling clean mock testing.
type ClientAPI interface {
	manager.UploadAPIClient
	GetObject(ctx context.Context, params *awss3.GetObjectInput, optFns ...func(*awss3.Options)) (*awss3.GetObjectOutput, error)
	HeadObject(ctx context.Context, params *awss3.HeadObjectInput, optFns ...func(*awss3.Options)) (*awss3.HeadObjectOutput, error)
	DeleteObject(ctx context.Context, params *awss3.DeleteObjectInput, optFns ...func(*awss3.Options)) (*awss3.DeleteObjectOutput, error)
	HeadBucket(ctx context.Context, params *awss3.HeadBucketInput, optFns ...func(*awss3.Options)) (*awss3.HeadBucketOutput, error)
}

// Uploader abstracts manager.Uploader for streaming Put calls.
type Uploader interface {
	Upload(ctx context.Context, input *awss3.PutObjectInput, opts ...func(*manager.Uploader)) (*manager.UploadOutput, error)
}

// Store implements storage.BlobStorage over any S3-compatible object store.
type Store struct {
	id             string
	bucket         string
	prefix         string
	readOnly       bool
	client         ClientAPI
	uploader       Uploader
	s3Opts         []func(*awss3.Options)
	healthCacheTTL time.Duration

	healthMu    sync.Mutex
	lastCheckAt time.Time
	lastErr     error
	nowFn       func() time.Time
}

// BuildS3Options builds the mandatory aws-sdk-go-v2 S3 client options compatible with AWS S3, R2, MinIO, and OSS.
func BuildS3Options(cfg Config) func(*awss3.Options) {
	return func(o *awss3.Options) {
		if cfg.Endpoint != "" {
			o.BaseEndpoint = aws.String(cfg.Endpoint)
		}
		o.UsePathStyle = cfg.ForcePathStyle
		// Critical for R2 / MinIO / OSS compatibility with newer aws-sdk-go-v2 defaults.
		o.RequestChecksumCalculation = aws.RequestChecksumCalculationWhenRequired
		o.ResponseChecksumValidation = aws.ResponseChecksumValidationWhenRequired
	}
}

// New constructs a live S3 BlobStorage backed by aws-sdk-go-v2.
func New(ctx context.Context, cfg Config) (*Store, error) {
	if cfg.ID == "" {
		cfg.ID = "s3"
	}
	if cfg.Bucket == "" {
		return nil, errors.New("s3 bucket must not be empty")
	}
	if cfg.Region == "" {
		cfg.Region = "auto"
	}

	loadOpts := []func(*awsconfig.LoadOptions) error{
		awsconfig.WithRegion(cfg.Region),
		awsconfig.WithRequestChecksumCalculation(aws.RequestChecksumCalculationWhenRequired),
		awsconfig.WithResponseChecksumValidation(aws.ResponseChecksumValidationWhenRequired),
	}
	if cfg.AccessKey != "" || cfg.SecretKey != "" {
		loadOpts = append(loadOpts, awsconfig.WithCredentialsProvider(
			credentials.NewStaticCredentialsProvider(cfg.AccessKey, cfg.SecretKey, ""),
		))
	}

	awsCfg, err := awsconfig.LoadDefaultConfig(ctx, loadOpts...)
	if err != nil {
		return nil, fmt.Errorf("load aws config: %w", err)
	}

	optFn := BuildS3Options(cfg)
	client := awss3.NewFromConfig(awsCfg, optFn)
	uploader := manager.NewUploader(client, func(u *manager.Uploader) {
		u.ClientOptions = append(u.ClientOptions, optFn)
	})

	return NewWithClient(cfg, client, uploader, optFn), nil
}

// NewWithClient constructs an S3 Store with injected client/uploader (ideal for unit tests).
func NewWithClient(cfg Config, client ClientAPI, uploader Uploader, optFns ...func(*awss3.Options)) *Store {
	if cfg.ID == "" {
		cfg.ID = "s3"
	}
	if cfg.HealthCacheTTL <= 0 {
		cfg.HealthCacheTTL = 15 * time.Second
	}
	if uploader == nil && client != nil {
		uploader = manager.NewUploader(client, func(u *manager.Uploader) {
			u.ClientOptions = append(u.ClientOptions, optFns...)
		})
	}
	return &Store{
		id:             cfg.ID,
		bucket:         cfg.Bucket,
		prefix:         strings.Trim(cfg.Prefix, "/"),
		readOnly:       cfg.ReadOnly,
		client:         client,
		uploader:       uploader,
		s3Opts:         optFns,
		healthCacheTTL: cfg.HealthCacheTTL,
		nowFn:          time.Now,
	}
}

func (s *Store) ID() string   { return s.id }
func (s *Store) Kind() string { return "s3" }

func (s *Store) Capabilities() storage.Capabilities {
	// MVP disables browser presign direct uploads to preserve server-verified CAS integrity.
	return storage.Capabilities{
		PresignPut: false,
		PresignGet: false,
		RangeRead:  true,
	}
}

func (s *Store) fullKey(key string) string {
	key = strings.TrimLeft(key, "/")
	if s.prefix == "" {
		return key
	}
	return s.prefix + "/" + key
}

func (s *Store) Put(ctx context.Context, key string, r io.Reader, size int64, opts storage.PutOptions) (storage.ObjectInfo, error) {
	if s.readOnly {
		return storage.ObjectInfo{}, storage.ErrReadOnly
	}
	contentType := opts.ContentType
	if contentType == "" {
		contentType = "application/octet-stream"
	}
	in := &awss3.PutObjectInput{
		Bucket:      aws.String(s.bucket),
		Key:         aws.String(s.fullKey(key)),
		Body:        r,
		ContentType: aws.String(contentType),
	}
	out, err := s.uploader.Upload(ctx, in, func(u *manager.Uploader) {
		u.ClientOptions = append(u.ClientOptions, s.s3Opts...)
	})
	if err != nil {
		return storage.ObjectInfo{}, fmt.Errorf("s3 upload %q: %w", key, err)
	}
	etag := opts.SHA256Hex
	if out != nil && out.ETag != nil {
		etag = strings.Trim(*out.ETag, `"`)
	}
	return storage.ObjectInfo{
		Key:         key,
		Size:        size,
		ContentType: contentType,
		ETag:        etag,
	}, nil
}

func (s *Store) Get(ctx context.Context, key string) (io.ReadCloser, storage.ObjectInfo, error) {
	out, err := s.client.GetObject(ctx, &awss3.GetObjectInput{
		Bucket: aws.String(s.bucket),
		Key:    aws.String(s.fullKey(key)),
	}, s.s3Opts...)
	if err != nil {
		if isS3NotFound(err) {
			return nil, storage.ObjectInfo{}, storage.ErrNotFound
		}
		return nil, storage.ObjectInfo{}, fmt.Errorf("s3 get %q: %w", key, err)
	}
	return out.Body, objectInfoFromGet(key, out), nil
}

func (s *Store) OpenRange(ctx context.Context, key string, offset, length int64) (io.ReadCloser, storage.ObjectInfo, error) {
	if offset < 0 || length < 0 {
		return nil, storage.ObjectInfo{}, errors.New("invalid range offset or length")
	}
	var rangeHeader string
	if length > 0 {
		rangeHeader = fmt.Sprintf("bytes=%d-%d", offset, offset+length-1)
	} else {
		rangeHeader = fmt.Sprintf("bytes=%d-", offset)
	}
	out, err := s.client.GetObject(ctx, &awss3.GetObjectInput{
		Bucket: aws.String(s.bucket),
		Key:    aws.String(s.fullKey(key)),
		Range:  aws.String(rangeHeader),
	}, s.s3Opts...)
	if err != nil {
		if isS3NotFound(err) {
			return nil, storage.ObjectInfo{}, storage.ErrNotFound
		}
		return nil, storage.ObjectInfo{}, fmt.Errorf("s3 range get %q: %w", key, err)
	}
	return out.Body, objectInfoFromGet(key, out), nil
}

func (s *Store) Stat(ctx context.Context, key string) (storage.ObjectInfo, error) {
	out, err := s.client.HeadObject(ctx, &awss3.HeadObjectInput{
		Bucket: aws.String(s.bucket),
		Key:    aws.String(s.fullKey(key)),
	}, s.s3Opts...)
	if err != nil {
		if isS3NotFound(err) {
			return storage.ObjectInfo{}, storage.ErrNotFound
		}
		return storage.ObjectInfo{}, fmt.Errorf("s3 stat %q: %w", key, err)
	}
	info := storage.ObjectInfo{Key: key}
	if out.ContentLength != nil {
		info.Size = *out.ContentLength
	}
	if out.ContentType != nil {
		info.ContentType = *out.ContentType
	}
	if out.ETag != nil {
		info.ETag = strings.Trim(*out.ETag, `"`)
	}
	return info, nil
}

func (s *Store) Delete(ctx context.Context, key string) error {
	if s.readOnly {
		return storage.ErrReadOnly
	}
	_, err := s.client.DeleteObject(ctx, &awss3.DeleteObjectInput{
		Bucket: aws.String(s.bucket),
		Key:    aws.String(s.fullKey(key)),
	}, s.s3Opts...)
	if err != nil && !isS3NotFound(err) {
		return fmt.Errorf("s3 delete %q: %w", key, err)
	}
	return nil
}

// HealthCheck executes HeadBucket with a 15-second short cache to prevent probe API bill amplification.
func (s *Store) HealthCheck(ctx context.Context) error {
	now := s.nowFn()
	s.healthMu.Lock()
	if !s.lastCheckAt.IsZero() && now.Sub(s.lastCheckAt) < s.healthCacheTTL {
		err := s.lastErr
		s.healthMu.Unlock()
		return err
	}
	s.healthMu.Unlock()

	_, err := s.client.HeadBucket(ctx, &awss3.HeadBucketInput{
		Bucket: aws.String(s.bucket),
	}, s.s3Opts...)

	s.healthMu.Lock()
	s.lastCheckAt = s.nowFn()
	s.lastErr = err
	s.healthMu.Unlock()

	if err != nil {
		return fmt.Errorf("s3 head bucket %q: %w", s.bucket, err)
	}
	return nil
}

func objectInfoFromGet(key string, out *awss3.GetObjectOutput) storage.ObjectInfo {
	info := storage.ObjectInfo{Key: key}
	if out.ContentLength != nil {
		info.Size = *out.ContentLength
	}
	if out.ContentType != nil {
		info.ContentType = *out.ContentType
	}
	if out.ETag != nil {
		info.ETag = strings.Trim(*out.ETag, `"`)
	}
	return info
}

func isS3NotFound(err error) bool {
	if err == nil {
		return false
	}
	var noSuchKey *types.NoSuchKey
	if errors.As(err, &noSuchKey) {
		return true
	}
	var notFound *types.NotFound
	if errors.As(err, &notFound) {
		return true
	}
	var apiErr smithy.APIError
	if errors.As(err, &apiErr) {
		code := apiErr.ErrorCode()
		if code == "NotFound" || code == "NoSuchKey" || code == "404" {
			return true
		}
	}
	return false
}
