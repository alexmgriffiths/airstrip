package awsx

import (
	"context"
	"errors"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	s3types "github.com/aws/aws-sdk-go-v2/service/s3/types"
)

// Buckets removes app buckets that CloudFormation retained or left behind.
type Buckets interface {
	// EmptyAndDelete deletes every object then the bucket. Missing bucket is
	// not an error.
	EmptyAndDelete(ctx context.Context, name string) error
	// Empty reports whether the bucket exists and, if so, whether it holds
	// no objects, versions or delete markers.
	Empty(ctx context.Context, name string) (exists, empty bool, err error)
}

type bucketClient struct{ c *s3.Client }

func (b *bucketClient) Empty(ctx context.Context, name string) (bool, bool, error) {
	out, err := b.c.ListObjectVersions(ctx, &s3.ListObjectVersionsInput{Bucket: aws.String(name), MaxKeys: aws.Int32(1)})
	if err != nil {
		if strings.Contains(err.Error(), "NoSuchBucket") || strings.Contains(err.Error(), "NotFound") {
			return false, false, nil
		}
		return false, false, err
	}
	return true, len(out.Versions) == 0 && len(out.DeleteMarkers) == 0, nil
}

func (b *bucketClient) EmptyAndDelete(ctx context.Context, name string) error {
	// App buckets are versioned, so every version and every delete marker
	// has to go before the bucket will delete; a plain object listing would
	// leave the history behind and the DeleteBucket call would fail.
	var keyMarker, versionMarker *string
	for {
		out, err := b.c.ListObjectVersions(ctx, &s3.ListObjectVersionsInput{
			Bucket: aws.String(name), KeyMarker: keyMarker, VersionIdMarker: versionMarker,
		})
		if err != nil {
			if strings.Contains(err.Error(), "NoSuchBucket") {
				return nil
			}
			return err
		}
		ids := make([]s3types.ObjectIdentifier, 0, len(out.Versions)+len(out.DeleteMarkers))
		for _, v := range out.Versions {
			ids = append(ids, s3types.ObjectIdentifier{Key: v.Key, VersionId: v.VersionId})
		}
		for _, m := range out.DeleteMarkers {
			ids = append(ids, s3types.ObjectIdentifier{Key: m.Key, VersionId: m.VersionId})
		}
		if len(ids) > 0 {
			if _, err := b.c.DeleteObjects(ctx, &s3.DeleteObjectsInput{Bucket: aws.String(name), Delete: &s3types.Delete{Objects: ids, Quiet: aws.Bool(true)}}); err != nil {
				return err
			}
		}
		if !aws.ToBool(out.IsTruncated) {
			break
		}
		keyMarker, versionMarker = out.NextKeyMarker, out.NextVersionIdMarker
	}
	_, err := b.c.DeleteBucket(ctx, &s3.DeleteBucketInput{Bucket: aws.String(name)})
	if err != nil && strings.Contains(err.Error(), "NoSuchBucket") {
		return nil
	}
	if err != nil {
		return errors.New("delete bucket " + name + ": " + err.Error())
	}
	return nil
}
