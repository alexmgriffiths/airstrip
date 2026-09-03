package awsx

import (
	"context"
	"errors"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	s3types "github.com/aws/aws-sdk-go-v2/service/s3/types"
)

// Buckets removes app buckets that CloudFormation retained.
type Buckets interface {
	// EmptyAndDelete deletes every object then the bucket. Missing bucket is
	// not an error.
	EmptyAndDelete(ctx context.Context, name string) error
}

type bucketClient struct{ c *s3.Client }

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
