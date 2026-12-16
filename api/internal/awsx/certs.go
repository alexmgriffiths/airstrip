package awsx

import (
	"context"
	"errors"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/acm"
	acmtypes "github.com/aws/aws-sdk-go-v2/service/acm/types"
	elbv2 "github.com/aws/aws-sdk-go-v2/service/elasticloadbalancingv2"
	elbtypes "github.com/aws/aws-sdk-go-v2/service/elasticloadbalancingv2/types"
)

// CertificateInfo is what the control plane needs to know about one ACM
// certificate: where it is, and the CNAME the domain's owner has to create
// for DNS validation (empty until ACM has worked it out, usually seconds
// after the request).
type CertificateInfo struct {
	Status          string // ACM status: PENDING_VALIDATION, ISSUED, FAILED, VALIDATION_TIMED_OUT, ...
	ValidationName  string
	ValidationValue string
	FailureReason   string // ACM's reason when Status is FAILED, "" otherwise
}

// Certificates requests, inspects and removes ACM certificates for custom
// domains. One certificate per domain, DNS-validated by the domain's owner.
type Certificates interface {
	// Request asks ACM for a DNS-validated certificate for one hostname and
	// returns its ARN. The tags mark it as the platform's.
	Request(ctx context.Context, domain string, tags map[string]string) (arn string, err error)
	// Describe returns the certificate's status and validation record.
	// ErrNotFound if the certificate is gone.
	Describe(ctx context.Context, arn string) (CertificateInfo, error)
	// Delete removes a certificate; nil when it is already gone. ACM refuses
	// to delete a certificate that is still attached to a listener.
	Delete(ctx context.Context, arn string) error
}

// ErrQuotaExceeded: an AWS service quota stands in the way (the listener's
// certificate limit, 25 by default). Retrying will not help; a person has to
// raise the quota.
var ErrQuotaExceeded = errors.New("aws quota exceeded")

// Listeners attaches and detaches extra certificates on the shared HTTPS
// listener (SNI picks the right one per hostname).
type Listeners interface {
	// AddCertificate is idempotent: adding one that is already there is fine.
	AddCertificate(ctx context.Context, listenerArn, certArn string) error
	// RemoveCertificate is nil when the certificate is not on the listener.
	RemoveCertificate(ctx context.Context, listenerArn, certArn string) error
}

type certClient struct{ c *acm.Client }

func (c *certClient) Request(ctx context.Context, domain string, tags map[string]string) (string, error) {
	var t []acmtypes.Tag
	for k, v := range tags {
		t = append(t, acmtypes.Tag{Key: aws.String(k), Value: aws.String(v)})
	}
	out, err := c.c.RequestCertificate(ctx, &acm.RequestCertificateInput{
		DomainName:       aws.String(domain),
		ValidationMethod: acmtypes.ValidationMethodDns,
		Tags:             t,
	})
	if err != nil {
		return "", err
	}
	return aws.ToString(out.CertificateArn), nil
}

func (c *certClient) Describe(ctx context.Context, arn string) (CertificateInfo, error) {
	out, err := c.c.DescribeCertificate(ctx, &acm.DescribeCertificateInput{CertificateArn: aws.String(arn)})
	var nf *acmtypes.ResourceNotFoundException
	if errors.As(err, &nf) {
		return CertificateInfo{}, ErrNotFound
	}
	if err != nil {
		return CertificateInfo{}, err
	}
	d := out.Certificate
	if d == nil {
		return CertificateInfo{}, ErrNotFound
	}
	info := CertificateInfo{Status: string(d.Status), FailureReason: string(d.FailureReason)}
	for _, v := range d.DomainValidationOptions {
		if v.ResourceRecord != nil && v.ResourceRecord.Name != nil {
			info.ValidationName = aws.ToString(v.ResourceRecord.Name)
			info.ValidationValue = aws.ToString(v.ResourceRecord.Value)
			break
		}
	}
	return info, nil
}

func (c *certClient) Delete(ctx context.Context, arn string) error {
	_, err := c.c.DeleteCertificate(ctx, &acm.DeleteCertificateInput{CertificateArn: aws.String(arn)})
	var nf *acmtypes.ResourceNotFoundException
	if errors.As(err, &nf) {
		return nil
	}
	return err
}

type listenerClient struct{ c *elbv2.Client }

func (l *listenerClient) AddCertificate(ctx context.Context, listenerArn, certArn string) error {
	_, err := l.c.AddListenerCertificates(ctx, &elbv2.AddListenerCertificatesInput{
		ListenerArn:  aws.String(listenerArn),
		Certificates: []elbtypes.Certificate{{CertificateArn: aws.String(certArn)}},
	})
	var full *elbtypes.TooManyCertificatesException
	if errors.As(err, &full) {
		return ErrQuotaExceeded
	}
	return err
}

func (l *listenerClient) RemoveCertificate(ctx context.Context, listenerArn, certArn string) error {
	_, err := l.c.RemoveListenerCertificates(ctx, &elbv2.RemoveListenerCertificatesInput{
		ListenerArn:  aws.String(listenerArn),
		Certificates: []elbtypes.Certificate{{CertificateArn: aws.String(certArn)}},
	})
	var nf *elbtypes.CertificateNotFoundException
	if errors.As(err, &nf) {
		return nil
	}
	return err
}
