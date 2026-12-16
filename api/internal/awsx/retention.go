package awsx

import (
	"context"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/cloudfrontkeyvaluestore"
	"github.com/aws/aws-sdk-go-v2/service/iam"
	"github.com/aws/aws-sdk-go-v2/service/lambda"
	"github.com/aws/aws-sdk-go-v2/service/s3"
)

func (b *buildClient) CleanupExpiredRoles(ctx context.Context, platform string, before time.Time) error {
	pager := iam.NewListRolesPaginator(b.iam, &iam.ListRolesInput{PathPrefix: aws.String("/" + platform + "/build/")})
	for pager.HasMorePages() {
		page, err := pager.NextPage(ctx)
		if err != nil {
			return err
		}
		for _, r := range page.Roles {
			if r.CreateDate != nil && r.CreateDate.Before(before) {
				if err := b.deleteBuildRoleChecked(ctx, aws.ToString(r.Arn)); err != nil {
					return err
				}
			}
		}
	}
	return nil
}
func (f *functionClient) CleanupVersions(ctx context.Context, name string, before time.Time) error {
	keep := map[string]bool{"$LATEST": true}
	aliases := lambda.NewListAliasesPaginator(f.c, &lambda.ListAliasesInput{FunctionName: aws.String(name)})
	for aliases.HasMorePages() {
		page, err := aliases.NextPage(ctx)
		if isMissingFunctionError(err) {
			return nil
		}
		if err != nil {
			return err
		}
		for _, a := range page.Aliases {
			keep[aws.ToString(a.FunctionVersion)] = true
		}
	}
	versions := lambda.NewListVersionsByFunctionPaginator(f.c, &lambda.ListVersionsByFunctionInput{FunctionName: aws.String(name)})
	for versions.HasMorePages() {
		page, err := versions.NextPage(ctx)
		if err != nil {
			return err
		}
		for _, v := range page.Versions {
			if keep[aws.ToString(v.Version)] {
				continue
			}
			modified, err := time.Parse(time.RFC3339, aws.ToString(v.LastModified))
			if err != nil || !modified.Before(before) {
				continue
			}
			if _, err := f.c.DeleteFunction(ctx, &lambda.DeleteFunctionInput{FunctionName: aws.String(name), Qualifier: v.Version}); err != nil && !isMissingFunctionError(err) {
				return err
			}
		}
	}
	return nil
}
func (k *kvsClient) SizeBytes(ctx context.Context) (int64, error) {
	out, err := k.c.DescribeKeyValueStore(ctx, &cloudfrontkeyvaluestore.DescribeKeyValueStoreInput{KvsARN: aws.String(k.arn)})
	if err != nil {
		return 0, err
	}
	return aws.ToInt64(out.TotalSizeInBytes), nil
}
func (s *siteClient) DeleteObject(ctx context.Context, bucket, key string) error {
	_, err := s.c.DeleteObject(ctx, &s3.DeleteObjectInput{Bucket: aws.String(bucket), Key: aws.String(decodedObjectKey(key))})
	return err
}
func (s *siteClient) RestoreImmutable(ctx context.Context, bucket, artifact, mode, path string) error {
	decoded, err := url.PathUnescape(path)
	if err != nil {
		return err
	}
	path = decoded
	source := artifact + "/" + mode + path
	destination := strings.Split(artifact, "/")[0] + "/_immutable" + path
	// CopySource is an HTTP header; encode every source key segment, including
	// literal percent signs in generated filenames.
	_, err = s.c.CopyObject(ctx, &s3.CopyObjectInput{Bucket: aws.String(bucket), Key: aws.String(destination), CopySource: aws.String(url.PathEscape(bucket + "/" + source))})
	return err
}

func (s *stackClient) EnsureReleaseResources(ctx context.Context, name, template, role string, tags map[string]string, bind bool) (bool, error) {
	status, err := s.Status(ctx, name)
	if err != nil {
		return false, err
	}
	if status.State == StackInProgress {
		return false, nil
	}
	if status.State == StackFailed {
		return false, fmt.Errorf("release resources failed: %s", status.Reason)
	}
	if status.State == StackComplete && !bind {
		out, err := s.Outputs(ctx, name)
		if err != nil {
			return false, err
		}
		if out["Bound"] == "true" {
			return true, nil
		}
	}
	changed, err := s.Deploy(ctx, name, template, role, tags)
	return !changed, err
}

func decodedObjectKey(key string) string {
	decoded, err := url.PathUnescape(key)
	if err == nil {
		return decoded
	}
	return key
}

func (s *siteClient) CheckImmutableCapacity(ctx context.Context, bucket, artifact, mode string, paths []string) error {
	existing := map[string]int64{}
	var total int64
	prefix := strings.Split(artifact, "/")[0] + "/_immutable"
	pager := s3.NewListObjectsV2Paginator(s.c, &s3.ListObjectsV2Input{Bucket: aws.String(bucket), Prefix: aws.String(prefix + "/")})
	for pager.HasMorePages() {
		page, err := pager.NextPage(ctx)
		if err != nil {
			return err
		}
		for _, o := range page.Contents {
			size := aws.ToInt64(o.Size)
			existing[aws.ToString(o.Key)] = size
			total += size
		}
	}
	wanted := map[string]bool{}
	for _, p := range paths {
		wanted[artifact+"/"+mode+decodedObjectKey(p)] = true
	}
	pager = s3.NewListObjectsV2Paginator(s.c, &s3.ListObjectsV2Input{Bucket: aws.String(bucket), Prefix: aws.String(artifact + "/" + mode + "/")})
	for pager.HasMorePages() {
		page, err := pager.NextPage(ctx)
		if err != nil {
			return err
		}
		for _, o := range page.Contents {
			key := aws.ToString(o.Key)
			if !wanted[key] {
				continue
			}
			destination := prefix + strings.TrimPrefix(key, artifact+"/"+mode)
			total += aws.ToInt64(o.Size) - existing[destination]
		}
	}
	if total > 1<<30 {
		return fmt.Errorf("retained immutable assets exceed the app's 1 GiB allowance")
	}
	return nil
}

func (s *siteClient) CopyPrefix(ctx context.Context, bucket, source, destination string) error {
	pager := s3.NewListObjectsV2Paginator(s.c, &s3.ListObjectsV2Input{Bucket: aws.String(bucket), Prefix: aws.String(source)})
	for pager.HasMorePages() {
		page, err := pager.NextPage(ctx)
		if err != nil {
			return err
		}
		for _, o := range page.Contents {
			key := aws.ToString(o.Key)
			if _, err := s.c.CopyObject(ctx, &s3.CopyObjectInput{Bucket: aws.String(bucket), Key: aws.String(destination + strings.TrimPrefix(key, source)), CopySource: aws.String(url.PathEscape(bucket + "/" + key)), CopySourceIfMatch: o.ETag}); err != nil {
				return err
			}
		}
	}
	return nil
}
