package awsx

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/cloudfront"
	cftypes "github.com/aws/aws-sdk-go-v2/service/cloudfront/types"
	"github.com/aws/aws-sdk-go-v2/service/cloudfrontkeyvaluestore"
	kvtypes "github.com/aws/aws-sdk-go-v2/service/cloudfrontkeyvaluestore/types"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	s3types "github.com/aws/aws-sdk-go-v2/service/s3/types"
)

// --- distribution tenants ---------------------------------------------------
//
// Every app hostname is a tenant of one of the platform's multi-tenant
// CloudFront distributions (one per runtime: static, serverless, container),
// all in one connection group whose routing endpoint the wildcard CNAME
// points at. A tenant is the hostname, its certificate and its origin
// parameters; a custom domain is a tenant of its own with a certificate
// CloudFront issues once the domain points at the platform.

// TenantSpec is what a tenant is made of.
type TenantSpec struct {
	Name              string
	DistributionID    string
	ConnectionGroupID string
	Domains           []string
	// CertificateArn is an existing ACM certificate covering the domains
	// (the platform wildcard). Empty means ManagedCertificate: CloudFront
	// requests and validates one itself, over HTTP, once the domains point
	// at the platform.
	CertificateArn     string
	ManagedCertificate bool
	// Parameters are the distribution's tenant parameters (an origin
	// domain, an origin path), by name.
	Parameters map[string]string
	Tags       map[string]string
}

// TenantDomain is one hostname on a tenant and whether the edge serves it.
type TenantDomain struct {
	Domain string
	Active bool
}

// TenantInfo is a tenant as CloudFront reports it.
type TenantInfo struct {
	ID      string
	Arn     string
	Status  string // CloudFront's deployment status, "Deployed" once live
	Enabled bool
	Domains []TenantDomain
	// DistributionID and Parameters are what a sync compares against, so
	// an unchanged tenant is not rewritten on every deployment.
	DistributionID string
	Parameters     map[string]string
	// Certificate is the managed certificate's state when the tenant has
	// one: pending-validation, issued, failed, ... ("" for an explicit ARN).
	Certificate    string
	CertificateArn string
}

type Tenants interface {
	// Create makes the tenant and returns its id.
	Create(ctx context.Context, spec TenantSpec) (string, error)
	// Update replaces the tenant's domains, parameters and certificate.
	Update(ctx context.Context, id string, spec TenantSpec) error
	Get(ctx context.Context, id string) (TenantInfo, error)
	// Delete removes the tenant; a missing tenant is not an error.
	Delete(ctx context.Context, id string) error
}

type tenantClient struct{ c *cloudfront.Client }

func (t *tenantClient) Create(ctx context.Context, spec TenantSpec) (string, error) {
	in := &cloudfront.CreateDistributionTenantInput{
		DistributionId: aws.String(spec.DistributionID),
		Name:           aws.String(spec.Name),
		Domains:        domainItems(spec.Domains),
		Enabled:        aws.Bool(true),
		Parameters:     tenantParams(spec.Parameters),
	}
	if spec.ConnectionGroupID != "" {
		in.ConnectionGroupId = aws.String(spec.ConnectionGroupID)
	}
	if spec.CertificateArn != "" {
		in.Customizations = &cftypes.Customizations{Certificate: &cftypes.Certificate{Arn: aws.String(spec.CertificateArn)}}
	} else if spec.ManagedCertificate {
		in.ManagedCertificateRequest = &cftypes.ManagedCertificateRequest{ValidationTokenHost: cftypes.ValidationTokenHostCloudFront}
	}
	if len(spec.Tags) > 0 {
		var items []cftypes.Tag
		for k, v := range spec.Tags {
			items = append(items, cftypes.Tag{Key: aws.String(k), Value: aws.String(v)})
		}
		in.Tags = &cftypes.Tags{Items: items}
	}
	out, err := t.c.CreateDistributionTenant(ctx, in)
	if err != nil {
		return "", err
	}
	return aws.ToString(out.DistributionTenant.Id), nil
}

func (t *tenantClient) Update(ctx context.Context, id string, spec TenantSpec) error {
	cur, err := t.c.GetDistributionTenant(ctx, &cloudfront.GetDistributionTenantInput{Identifier: aws.String(id)})
	if err != nil {
		return wrapMissingTenant(err)
	}
	in := &cloudfront.UpdateDistributionTenantInput{
		Id:         aws.String(id),
		IfMatch:    cur.ETag,
		Domains:    domainItems(spec.Domains),
		Enabled:    aws.Bool(true),
		Parameters: tenantParams(spec.Parameters),
	}
	if spec.DistributionID != "" {
		in.DistributionId = aws.String(spec.DistributionID)
	}
	if spec.ConnectionGroupID != "" {
		in.ConnectionGroupId = aws.String(spec.ConnectionGroupID)
	}
	if spec.CertificateArn != "" {
		in.Customizations = &cftypes.Customizations{Certificate: &cftypes.Certificate{Arn: aws.String(spec.CertificateArn)}}
	} else if spec.ManagedCertificate {
		in.ManagedCertificateRequest = &cftypes.ManagedCertificateRequest{ValidationTokenHost: cftypes.ValidationTokenHostCloudFront}
	}
	_, err = t.c.UpdateDistributionTenant(ctx, in)
	return err
}

func (t *tenantClient) Get(ctx context.Context, id string) (TenantInfo, error) {
	out, err := t.c.GetDistributionTenant(ctx, &cloudfront.GetDistributionTenantInput{Identifier: aws.String(id)})
	if err != nil {
		return TenantInfo{}, wrapMissingTenant(err)
	}
	dt := out.DistributionTenant
	info := TenantInfo{ID: aws.ToString(dt.Id), Arn: aws.ToString(dt.Arn), Status: aws.ToString(dt.Status), Enabled: aws.ToBool(dt.Enabled), DistributionID: aws.ToString(dt.DistributionId), Parameters: map[string]string{}}
	for _, p := range dt.Parameters {
		info.Parameters[aws.ToString(p.Name)] = aws.ToString(p.Value)
	}
	for _, d := range dt.Domains {
		info.Domains = append(info.Domains, TenantDomain{Domain: aws.ToString(d.Domain), Active: d.Status == cftypes.DomainStatusActive})
	}
	if dt.Customizations != nil && dt.Customizations.Certificate != nil {
		info.CertificateArn = aws.ToString(dt.Customizations.Certificate.Arn)
	} else if mc, err := t.c.GetManagedCertificateDetails(ctx, &cloudfront.GetManagedCertificateDetailsInput{Identifier: aws.String(id)}); err == nil && mc.ManagedCertificateDetails != nil {
		info.Certificate = string(mc.ManagedCertificateDetails.CertificateStatus)
		info.CertificateArn = aws.ToString(mc.ManagedCertificateDetails.CertificateArn)
	}
	return info, nil
}

func (t *tenantClient) Delete(ctx context.Context, id string) error {
	cur, err := t.c.GetDistributionTenant(ctx, &cloudfront.GetDistributionTenantInput{Identifier: aws.String(id)})
	if err != nil {
		if errors.Is(wrapMissingTenant(err), ErrNotFound) {
			return nil
		}
		return err
	}
	// A tenant must be disabled before it can be deleted.
	if aws.ToBool(cur.DistributionTenant.Enabled) {
		upd, err := t.c.UpdateDistributionTenant(ctx, &cloudfront.UpdateDistributionTenantInput{Id: aws.String(id), IfMatch: cur.ETag, Enabled: aws.Bool(false)})
		if err != nil {
			return err
		}
		cur.ETag = upd.ETag
	}
	_, err = t.c.DeleteDistributionTenant(ctx, &cloudfront.DeleteDistributionTenantInput{Id: aws.String(id), IfMatch: cur.ETag})
	if err != nil && errors.Is(wrapMissingTenant(err), ErrNotFound) {
		return nil
	}
	return err
}

func domainItems(domains []string) []cftypes.DomainItem {
	out := make([]cftypes.DomainItem, 0, len(domains))
	for _, d := range domains {
		out = append(out, cftypes.DomainItem{Domain: aws.String(d)})
	}
	return out
}

func tenantParams(params map[string]string) []cftypes.Parameter {
	out := make([]cftypes.Parameter, 0, len(params))
	for k, v := range params {
		out = append(out, cftypes.Parameter{Name: aws.String(k), Value: aws.String(v)})
	}
	return out
}

func wrapMissingTenant(err error) error {
	if err == nil {
		return nil
	}
	msg := err.Error()
	if strings.Contains(msg, "EntityNotFound") || strings.Contains(msg, "NoSuchDistributionTenant") || strings.Contains(msg, "does not exist") {
		return ErrNotFound
	}
	return err
}

// --- key-value store ----------------------------------------------------------
//
// The CloudFront Function in front of static and serverless apps reads one
// entry per hostname: which artifact to serve, how paths resolve, whether
// the app is paused. Writing an entry is the deploy.

type KeyValues interface {
	Put(ctx context.Context, key, value string) error
	// Delete removes a key; a missing key is not an error.
	Delete(ctx context.Context, key string) error
}

type kvsClient struct {
	c   *cloudfrontkeyvaluestore.Client
	arn string
}

// NewKeyValues is a client for one store, by ARN.
func NewKeyValues(cfg aws.Config, arn string) KeyValues {
	return &kvsClient{c: cloudfrontkeyvaluestore.NewFromConfig(cfg), arn: arn}
}

func (k *kvsClient) etag(ctx context.Context) (*string, error) {
	out, err := k.c.DescribeKeyValueStore(ctx, &cloudfrontkeyvaluestore.DescribeKeyValueStoreInput{KvsARN: aws.String(k.arn)})
	if err != nil {
		return nil, err
	}
	return out.ETag, nil
}

func (k *kvsClient) Put(ctx context.Context, key, value string) error {
	// Writes are serialized by ETag; a concurrent deploy of another app
	// loses the race and simply tries again.
	var last error
	for attempt := 0; attempt < 5; attempt++ {
		etag, err := k.etag(ctx)
		if err != nil {
			return err
		}
		_, err = k.c.PutKey(ctx, &cloudfrontkeyvaluestore.PutKeyInput{KvsARN: aws.String(k.arn), Key: aws.String(key), Value: aws.String(value), IfMatch: etag})
		if err == nil {
			return nil
		}
		last = err
		if !strings.Contains(err.Error(), "ValidationException") && !strings.Contains(err.Error(), "ConflictException") {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Duration(200*(attempt+1)) * time.Millisecond):
		}
	}
	return last
}

func (k *kvsClient) Delete(ctx context.Context, key string) error {
	var last error
	for attempt := 0; attempt < 5; attempt++ {
		etag, err := k.etag(ctx)
		if err != nil {
			return err
		}
		_, err = k.c.DeleteKey(ctx, &cloudfrontkeyvaluestore.DeleteKeyInput{KvsARN: aws.String(k.arn), Key: aws.String(key), IfMatch: etag})
		if err == nil || strings.Contains(err.Error(), "ResourceNotFoundException") {
			return nil
		}
		last = err
		if !strings.Contains(err.Error(), "ConflictException") && !strings.Contains(err.Error(), "ValidationException") {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Duration(200*(attempt+1)) * time.Millisecond):
		}
	}
	return last
}

// --- sites bucket ------------------------------------------------------------
//
// Static and serverless builds upload under {slug}/{sha}/ in one platform
// bucket; the control plane only ever checks and removes prefixes.

type Sites interface {
	// Exists reports whether an object is in the bucket.
	Exists(ctx context.Context, bucket, key string) (bool, error)
	// Get reads one object whole (a small manifest).
	Get(ctx context.Context, bucket, key string) ([]byte, error)
	// DeletePrefix removes every object under a prefix.
	DeletePrefix(ctx context.Context, bucket, prefix string) error
	// ListPrefixes lists the common prefixes one level under prefix (the
	// shas kept for an app).
	ListPrefixes(ctx context.Context, bucket, prefix string) ([]string, error)
}

type siteClient struct{ c *s3.Client }

func (s *siteClient) Exists(ctx context.Context, bucket, key string) (bool, error) {
	_, err := s.c.HeadObject(ctx, &s3.HeadObjectInput{Bucket: aws.String(bucket), Key: aws.String(key)})
	if err != nil {
		if strings.Contains(err.Error(), "NotFound") || strings.Contains(err.Error(), "404") {
			return false, nil
		}
		return false, err
	}
	return true, nil
}

func (s *siteClient) Get(ctx context.Context, bucket, key string) ([]byte, error) {
	out, err := s.c.GetObject(ctx, &s3.GetObjectInput{Bucket: aws.String(bucket), Key: aws.String(key)})
	if err != nil {
		if strings.Contains(err.Error(), "NoSuchKey") || strings.Contains(err.Error(), "NotFound") {
			return nil, ErrNotFound
		}
		return nil, err
	}
	defer out.Body.Close()
	var buf []byte
	chunk := make([]byte, 64*1024)
	for {
		n, err := out.Body.Read(chunk)
		buf = append(buf, chunk[:n]...)
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		if len(buf) > 32<<20 {
			return nil, errors.New("object too large")
		}
	}
	return buf, nil
}

func (s *siteClient) DeletePrefix(ctx context.Context, bucket, prefix string) error {
	var token *string
	for {
		out, err := s.c.ListObjectsV2(ctx, &s3.ListObjectsV2Input{Bucket: aws.String(bucket), Prefix: aws.String(prefix), ContinuationToken: token})
		if err != nil {
			return err
		}
		if len(out.Contents) > 0 {
			ids := make([]s3types.ObjectIdentifier, 0, len(out.Contents))
			for _, o := range out.Contents {
				ids = append(ids, s3types.ObjectIdentifier{Key: o.Key})
			}
			deleted, err := s.c.DeleteObjects(ctx, &s3.DeleteObjectsInput{Bucket: aws.String(bucket), Delete: &s3types.Delete{Objects: ids, Quiet: aws.Bool(true)}})
			if err != nil {
				return err
			}
			if len(deleted.Errors) > 0 {
				return fmt.Errorf("delete artifact objects: %s", aws.ToString(deleted.Errors[0].Code))
			}
		}
		if !aws.ToBool(out.IsTruncated) {
			return nil
		}
		token = out.NextContinuationToken
	}
}

func (s *siteClient) ListPrefixes(ctx context.Context, bucket, prefix string) ([]string, error) {
	if !strings.HasSuffix(prefix, "/") {
		prefix += "/"
	}
	var out []string
	var token *string
	for {
		res, err := s.c.ListObjectsV2(ctx, &s3.ListObjectsV2Input{Bucket: aws.String(bucket), Prefix: aws.String(prefix), Delimiter: aws.String("/"), ContinuationToken: token})
		if err != nil {
			return nil, err
		}
		for _, p := range res.CommonPrefixes {
			out = append(out, strings.TrimSuffix(strings.TrimPrefix(aws.ToString(p.Prefix), prefix), "/"))
		}
		if !aws.ToBool(res.IsTruncated) {
			return out, nil
		}
		token = res.NextContinuationToken
	}
}

// PutMany commits up to fifty entries in one conditional KVS operation.
func (k *kvsClient) PutMany(ctx context.Context, values map[string]string) error {
	var items []kvtypes.PutKeyRequestListItem
	for key, value := range values {
		items = append(items, kvtypes.PutKeyRequestListItem{Key: aws.String(key), Value: aws.String(value)})
	}
	for start := 0; start < len(items); start += 50 {
		end := min(start+50, len(items))
		var last error
		for attempt := 0; attempt < 5; attempt++ {
			etag, err := k.etag(ctx)
			if err != nil {
				return err
			}
			_, last = k.c.UpdateKeys(ctx, &cloudfrontkeyvaluestore.UpdateKeysInput{KvsARN: aws.String(k.arn), IfMatch: etag, Puts: items[start:end]})
			if last == nil {
				break
			}
			if !strings.Contains(last.Error(), "ConflictException") && !strings.Contains(last.Error(), "ValidationException") {
				return last
			}
		}
		if last != nil {
			return last
		}
	}
	return nil
}
