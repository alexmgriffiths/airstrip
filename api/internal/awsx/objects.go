package awsx

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	s3types "github.com/aws/aws-sdk-go-v2/service/s3/types"
)

// ObjectInfo is one object as the Storage tab shows it.
type ObjectInfo struct {
	Key          string
	Size         int64
	LastModified time.Time
	ETag         string
	ContentType  string // only set by Head
}

// ObjectPage is one page of a delimiter listing: "folders" first, then objects.
type ObjectPage struct {
	Prefixes  []string
	Objects   []ObjectInfo
	NextToken string
}

// Objects is what the Storage tab needs from S3. Listing, deleting and
// folder creation go through the control plane; downloads and uploads use
// presigned URLs so the bytes never pass through the task.
type Objects interface {
	List(ctx context.Context, bucket, prefix, token string, max int32) (ObjectPage, error)
	Head(ctx context.Context, bucket, key string) (ObjectInfo, error)
	// PutEmpty writes a zero-byte object; with a trailing slash in the key it
	// is the "folder" convention the S3 console uses.
	PutEmpty(ctx context.Context, bucket, key string) error
	Delete(ctx context.Context, bucket string, keys []string) (int, error)
	PresignGet(ctx context.Context, bucket, key string, ttl time.Duration, downloadName string) (string, error)
	PresignPut(ctx context.Context, bucket, key, contentType string, ttl time.Duration) (string, error)
}

type objectClient struct {
	c  *s3.Client
	ps *s3.PresignClient
}

func newObjectClient(c *s3.Client) *objectClient {
	return &objectClient{c: c, ps: s3.NewPresignClient(c)}
}

func (o *objectClient) List(ctx context.Context, bucket, prefix, token string, max int32) (ObjectPage, error) {
	if max <= 0 || max > 1000 {
		max = 200
	}
	in := &s3.ListObjectsV2Input{
		Bucket:    aws.String(bucket),
		Prefix:    aws.String(prefix),
		Delimiter: aws.String("/"),
		MaxKeys:   aws.Int32(max),
	}
	if token != "" {
		in.ContinuationToken = aws.String(token)
	}
	out, err := o.c.ListObjectsV2(ctx, in)
	if err != nil {
		if strings.Contains(err.Error(), "NoSuchBucket") {
			return ObjectPage{}, ErrNotFound
		}
		return ObjectPage{}, err
	}
	page := ObjectPage{Prefixes: []string{}, Objects: []ObjectInfo{}}
	for _, p := range out.CommonPrefixes {
		page.Prefixes = append(page.Prefixes, aws.ToString(p.Prefix))
	}
	for _, c := range out.Contents {
		key := aws.ToString(c.Key)
		if key == prefix {
			// The zero-byte "folder" object for the prefix being listed.
			continue
		}
		page.Objects = append(page.Objects, ObjectInfo{
			Key:          key,
			Size:         aws.ToInt64(c.Size),
			LastModified: aws.ToTime(c.LastModified),
			ETag:         strings.Trim(aws.ToString(c.ETag), `"`),
		})
	}
	if aws.ToBool(out.IsTruncated) {
		page.NextToken = aws.ToString(out.NextContinuationToken)
	}
	return page, nil
}

func (o *objectClient) Head(ctx context.Context, bucket, key string) (ObjectInfo, error) {
	out, err := o.c.HeadObject(ctx, &s3.HeadObjectInput{Bucket: aws.String(bucket), Key: aws.String(key)})
	if err != nil {
		var nf *s3types.NotFound
		if errors.As(err, &nf) || strings.Contains(err.Error(), "NotFound") {
			return ObjectInfo{}, ErrNotFound
		}
		return ObjectInfo{}, err
	}
	return ObjectInfo{
		Key:          key,
		Size:         aws.ToInt64(out.ContentLength),
		LastModified: aws.ToTime(out.LastModified),
		ETag:         strings.Trim(aws.ToString(out.ETag), `"`),
		ContentType:  aws.ToString(out.ContentType),
	}, nil
}

func (o *objectClient) PutEmpty(ctx context.Context, bucket, key string) error {
	_, err := o.c.PutObject(ctx, &s3.PutObjectInput{
		Bucket:        aws.String(bucket),
		Key:           aws.String(key),
		Body:          bytes.NewReader(nil),
		ContentLength: aws.Int64(0),
	})
	return err
}

func (o *objectClient) Delete(ctx context.Context, bucket string, keys []string) (int, error) {
	deleted := 0
	for i := 0; i < len(keys); i += 1000 {
		end := min(i+1000, len(keys))
		ids := make([]s3types.ObjectIdentifier, 0, end-i)
		for _, k := range keys[i:end] {
			ids = append(ids, s3types.ObjectIdentifier{Key: aws.String(k)})
		}
		out, err := o.c.DeleteObjects(ctx, &s3.DeleteObjectsInput{
			Bucket: aws.String(bucket),
			Delete: &s3types.Delete{Objects: ids, Quiet: aws.Bool(false)},
		})
		if err != nil {
			return deleted, err
		}
		deleted += len(out.Deleted)
		if len(out.Errors) > 0 {
			return deleted, errors.New("some objects could not be deleted: " + aws.ToString(out.Errors[0].Message))
		}
	}
	return deleted, nil
}

func (o *objectClient) PresignGet(ctx context.Context, bucket, key string, ttl time.Duration, downloadName string) (string, error) {
	in := &s3.GetObjectInput{Bucket: aws.String(bucket), Key: aws.String(key)}
	if downloadName != "" {
		in.ResponseContentDisposition = aws.String(`attachment; filename="` + strings.ReplaceAll(downloadName, `"`, "") + `"`)
	}
	out, err := o.ps.PresignGetObject(ctx, in, s3.WithPresignExpires(ttl))
	if err != nil {
		return "", err
	}
	return out.URL, nil
}

func (o *objectClient) PresignPut(ctx context.Context, bucket, key, contentType string, ttl time.Duration) (string, error) {
	in := &s3.PutObjectInput{Bucket: aws.String(bucket), Key: aws.String(key)}
	if contentType != "" {
		in.ContentType = aws.String(contentType)
	}
	out, err := o.ps.PresignPutObject(ctx, in, s3.WithPresignExpires(ttl))
	if err != nil {
		return "", err
	}
	return out.URL, nil
}
