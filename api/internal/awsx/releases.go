package awsx

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/lambda"
	lt "github.com/aws/aws-sdk-go-v2/service/lambda/types"
)

// Release prepares an immutable alias and (for HTTP functions) its own URL.
// A retry reuses an existing alias; it never repoints an already published one.
func (f *functionClient) Release(ctx context.Context, name, bucket, key, release string, env map[string]string, healthPath, secret string) (string, error) {
	_, err := f.c.GetAlias(ctx, &lambda.GetAliasInput{FunctionName: aws.String(name), Name: aws.String(release)})
	if isMissingFunctionError(err) {
		if err := f.UpdateCode(ctx, name, bucket, key); err != nil {
			return "", err
		}
		if err := f.SetEnv(ctx, name, env); err != nil {
			return "", err
		}
		ver, err := f.c.PublishVersion(ctx, &lambda.PublishVersionInput{FunctionName: aws.String(name)})
		if err != nil {
			return "", err
		}
		_, err = f.c.CreateAlias(ctx, &lambda.CreateAliasInput{FunctionName: aws.String(name), Name: aws.String(release), FunctionVersion: ver.Version})
		if err != nil {
			return "", err
		}
	} else if err != nil {
		return "", err
	}
	if !strings.HasSuffix(name, "-server") && !strings.HasSuffix(name, "-image") {
		return "", nil
	}
	u, err := f.c.GetFunctionUrlConfig(ctx, &lambda.GetFunctionUrlConfigInput{FunctionName: aws.String(name), Qualifier: aws.String(release)})
	var endpoint string
	if isMissingFunctionError(err) {
		out, e := f.c.CreateFunctionUrlConfig(ctx, &lambda.CreateFunctionUrlConfigInput{FunctionName: aws.String(name), Qualifier: aws.String(release), AuthType: lt.FunctionUrlAuthTypeNone, InvokeMode: lt.InvokeModeResponseStream})
		if e != nil {
			return "", e
		}
		endpoint = aws.ToString(out.FunctionUrl)
	} else if err != nil {
		return "", err
	} else {
		endpoint = aws.ToString(u.FunctionUrl)
	}
	for _, action := range []string{"lambda:InvokeFunctionUrl", "lambda:InvokeFunction"} {
		in := &lambda.AddPermissionInput{FunctionName: aws.String(name), Qualifier: aws.String(release), StatementId: aws.String(strings.TrimPrefix(action, "lambda:")), Action: aws.String(action), Principal: aws.String("*")}
		if action == "lambda:InvokeFunctionUrl" {
			in.FunctionUrlAuthType = lt.FunctionUrlAuthTypeNone
		} else {
			in.InvokedViaFunctionUrl = aws.Bool(true)
		}
		_, err := f.c.AddPermission(ctx, in)
		var conflict *lt.ResourceConflictException
		if err != nil && !errors.As(err, &conflict) {
			return "", err
		}
	}
	if healthPath != "" {
		if err := probeRelease(ctx, endpoint, healthPath, secret); err != nil {
			return "", err
		}
	}
	return strings.TrimSuffix(strings.TrimPrefix(endpoint, "https://"), "/"), nil
}

func isMissingFunctionError(err error) bool { return err != nil && isMissingFunction(err) }

func probeRelease(ctx context.Context, endpoint, path, secret string) error {
	client := &http.Client{Timeout: 35 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	var last error
	for attempt := 0; attempt < 3; attempt++ {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(endpoint, "/")+"/"+strings.TrimLeft(path, "/"), nil)
		if err != nil {
			return err
		}
		req.Header.Set("x-origin-verify", secret)
		res, err := client.Do(req)
		if err == nil {
			_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 64<<10))
			res.Body.Close()
			if res.StatusCode >= 200 && res.StatusCode < 400 {
				return nil
			}
			err = fmt.Errorf("health check at %s returned %d", path, res.StatusCode)
		}
		last = err
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Second):
		}
	}
	return fmt.Errorf("release did not become healthy: %w", last)
}

// DeleteRelease removes an obsolete URL, alias and published code version.
// $LATEST and aliases not owned by this deployment are never touched.
func (f *functionClient) DeleteRelease(ctx context.Context, name, release string) error {
	if len(release) != 33 || release[0] != 'r' {
		return errors.New("invalid release alias")
	}
	alias, err := f.c.GetAlias(ctx, &lambda.GetAliasInput{FunctionName: aws.String(name), Name: aws.String(release)})
	if isMissingFunctionError(err) {
		return nil
	}
	if err != nil {
		return err
	}
	_, err = f.c.DeleteFunctionUrlConfig(ctx, &lambda.DeleteFunctionUrlConfigInput{FunctionName: aws.String(name), Qualifier: aws.String(release)})
	if err != nil && !isMissingFunctionError(err) {
		return err
	}
	_, err = f.c.DeleteAlias(ctx, &lambda.DeleteAliasInput{FunctionName: aws.String(name), Name: aws.String(release)})
	if err != nil && !isMissingFunctionError(err) {
		return err
	}
	_, err = f.c.DeleteFunction(ctx, &lambda.DeleteFunctionInput{FunctionName: aws.String(name), Qualifier: alias.FunctionVersion})
	if isMissingFunctionError(err) {
		return nil
	}
	return err
}
