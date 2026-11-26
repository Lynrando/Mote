package s3

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	awss3 "github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"

	"github.com/Lynrando/Mote/internal/store/storage"
)

type mockS3Client struct {
	mu              sync.Mutex
	objects         map[string][]byte
	contentTypes    map[string]string
	headBucketCalls atomic.Int32
	headBucketErr   error
}

func newMockS3Client() *mockS3Client {
	return &mockS3Client{
		objects:      make(map[string][]byte),
		contentTypes: make(map[string]string),
	}
}

func (m *mockS3Client) PutObject(_ context.Context, in *awss3.PutObjectInput, _ ...func(*awss3.Options)) (*awss3.PutObjectOutput, error) {
	data, err := io.ReadAll(in.Body)
	if err != nil {
		return nil, err
	}
	m.mu.Lock()
	m.objects[*in.Key] = data
	if in.ContentType != nil {
		m.contentTypes[*in.Key] = *in.ContentType
	}
	m.mu.Unlock()
	return &awss3.PutObjectOutput{ETag: aws.String(`"mock-etag"`)}, nil
}

func (m *mockS3Client) UploadPart(_ context.Context, _ *awss3.UploadPartInput, _ ...func(*awss3.Options)) (*awss3.UploadPartOutput, error) {
	return nil, fmt.Errorf("multipart not expected for small test blobs")
}

func (m *mockS3Client) CreateMultipartUpload(_ context.Context, _ *awss3.CreateMultipartUploadInput, _ ...func(*awss3.Options)) (*awss3.CreateMultipartUploadOutput, error) {
	return nil, fmt.Errorf("multipart not expected")
}

func (m *mockS3Client) CompleteMultipartUpload(_ context.Context, _ *awss3.CompleteMultipartUploadInput, _ ...func(*awss3.Options)) (*awss3.CompleteMultipartUploadOutput, error) {
	return nil, fmt.Errorf("multipart not expected")
}

func (m *mockS3Client) AbortMultipartUpload(_ context.Context, _ *awss3.AbortMultipartUploadInput, _ ...func(*awss3.Options)) (*awss3.AbortMultipartUploadOutput, error) {
	return nil, nil
}

func (m *mockS3Client) GetObject(_ context.Context, in *awss3.GetObjectInput, _ ...func(*awss3.Options)) (*awss3.GetObjectOutput, error) {
	m.mu.Lock()
	data, ok := m.objects[*in.Key]
	ct := m.contentTypes[*in.Key]
	m.mu.Unlock()
	if !ok {
		return nil, &types.NoSuchKey{}
	}
	slice := data
	if in.Range != nil && strings.HasPrefix(*in.Range, "bytes=") {
		parts := strings.SplitN(strings.TrimPrefix(*in.Range, "bytes="), "-", 2)
		start, _ := strconv.Atoi(parts[0])
		end := len(data) - 1
		if parts[1] != "" {
			end, _ = strconv.Atoi(parts[1])
		}
		slice = data[start : end+1]
	}
	cl := int64(len(slice))
	return &awss3.GetObjectOutput{
		Body:          io.NopCloser(bytes.NewReader(slice)),
		ContentLength: &cl,
		ContentType:   aws.String(ct),
		ETag:          aws.String(`"mock-etag"`),
	}, nil
}

func (m *mockS3Client) HeadObject(_ context.Context, in *awss3.HeadObjectInput, _ ...func(*awss3.Options)) (*awss3.HeadObjectOutput, error) {
	m.mu.Lock()
	data, ok := m.objects[*in.Key]
	ct := m.contentTypes[*in.Key]
	m.mu.Unlock()
	if !ok {
		return nil, &types.NotFound{}
	}
	cl := int64(len(data))
	return &awss3.HeadObjectOutput{
		ContentLength: &cl,
		ContentType:   aws.String(ct),
		ETag:          aws.String(`"mock-etag"`),
	}, nil
}

func (m *mockS3Client) DeleteObject(_ context.Context, in *awss3.DeleteObjectInput, _ ...func(*awss3.Options)) (*awss3.DeleteObjectOutput, error) {
	m.mu.Lock()
	delete(m.objects, *in.Key)
	delete(m.contentTypes, *in.Key)
	m.mu.Unlock()
	return &awss3.DeleteObjectOutput{}, nil
}

func (m *mockS3Client) HeadBucket(_ context.Context, _ *awss3.HeadBucketInput, _ ...func(*awss3.Options)) (*awss3.HeadBucketOutput, error) {
	m.headBucketCalls.Add(1)
	if m.headBucketErr != nil {
		return nil, m.headBucketErr
	}
	return &awss3.HeadBucketOutput{}, nil
}

func TestS3OptionsCompatForR2MinIOOSS(t *testing.T) {
	optFn := BuildS3Options(Config{
		Endpoint:       "https://acct.r2.cloudflarestorage.com",
		ForcePathStyle: true,
	})
	var opts awss3.Options
	optFn(&opts)

	if opts.BaseEndpoint == nil || *opts.BaseEndpoint != "https://acct.r2.cloudflarestorage.com" {
		t.Fatalf("BaseEndpoint not configured: %v", opts.BaseEndpoint)
	}
	if !opts.UsePathStyle {
		t.Fatal("expected UsePathStyle=true")
	}
	if opts.RequestChecksumCalculation != aws.RequestChecksumCalculationWhenRequired {
		t.Fatalf("expected RequestChecksumCalculationWhenRequired, got %v", opts.RequestChecksumCalculation)
	}
	if opts.ResponseChecksumValidation != aws.ResponseChecksumValidationWhenRequired {
		t.Fatalf("expected ResponseChecksumValidationWhenRequired, got %v", opts.ResponseChecksumValidation)
	}
}

func TestMockS3OperationsAndHealthCache(t *testing.T) {
	ctx := context.Background()
	mock := newMockS3Client()
	st := NewWithClient(Config{
		ID:             "r2-prod",
		Bucket:         "mote-blobs",
		Prefix:         "v1",
		HealthCacheTTL: 15 * time.Second,
	}, mock, nil, BuildS3Options(Config{Endpoint: "https://r2.test"}))

	now := time.Unix(1_700_000_000, 0)
	st.nowFn = func() time.Time { return now }

	// HealthCheck should cache HeadBucket for 15s.
	for i := 0; i < 5; i++ {
		if err := st.HealthCheck(ctx); err != nil {
			t.Fatalf("HealthCheck #%d failed: %v", i, err)
		}
	}
	if got := mock.headBucketCalls.Load(); got != 1 {
		t.Fatalf("expected 1 HeadBucket call within 15s cache, got %d", got)
	}
	now = now.Add(16 * time.Second)
	if err := st.HealthCheck(ctx); err != nil {
		t.Fatalf("HealthCheck after TTL failed: %v", err)
	}
	if got := mock.headBucketCalls.Load(); got != 2 {
		t.Fatalf("expected 2nd HeadBucket call after TTL expiry, got %d", got)
	}

	// Put / Stat / Get / OpenRange / Delete
	body := []byte("0123456789abcdef")
	key := "blobs/ab/cd/abcd"
	if _, err := st.Put(ctx, key, bytes.NewReader(body), int64(len(body)), storage.PutOptions{
		ContentType: "application/octet-stream",
	}); err != nil {
		t.Fatalf("S3 Put: %v", err)
	}
	info, err := st.Stat(ctx, key)
	if err != nil || info.Size != 16 {
		t.Fatalf("S3 Stat: info=%+v err=%v", info, err)
	}
	rc, _, err := st.OpenRange(ctx, key, 4, 6)
	if err != nil {
		t.Fatalf("S3 OpenRange: %v", err)
	}
	part, _ := io.ReadAll(rc)
	_ = rc.Close()
	if string(part) != "456789" {
		t.Fatalf("S3 OpenRange got %q, want 456789", string(part))
	}
	if err := st.Delete(ctx, key); err != nil {
		t.Fatalf("S3 Delete: %v", err)
	}
	if _, err := st.Stat(ctx, key); err != storage.ErrNotFound {
		t.Fatalf("expected ErrNotFound after delete, got %v", err)
	}
}
