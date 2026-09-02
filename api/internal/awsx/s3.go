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
	var token *string
	for {
		out, err := b.c.ListObjectsV2(ctx, &s3.ListObjectsV2Input{Bucket: aws.String(name), ContinuationToken: token})
		if err != nil {
			if strings.Contains(err.Error(), "NoSuchBucket") {
				return nil
			}
			return err
		}
		if len(out.Contents) > 0 {
			ids := make([]s3types.ObjectIdentifier, 0, len(out.Contents))
			for _, o := range out.Contents {
				ids = append(ids, s3types.ObjectIdentifier{Key: o.Key})
			}
			if _, err := b.c.DeleteObjects(ctx, &s3.DeleteObjectsInput{Bucket: aws.String(name), Delete: &s3types.Delete{Objects: ids, Quiet: aws.Bool(true)}}); err != nil {
				return err
			}
		}
		if !aws.ToBool(out.IsTruncated) {
			break
		}
		token = out.NextContinuationToken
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
