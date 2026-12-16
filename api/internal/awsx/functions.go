package awsx

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/lambda"
	lambdatypes "github.com/aws/aws-sdk-go-v2/service/lambda/types"
)

// Functions is what a serverless deploy does to an app's functions once
// their stack exists: swap the code, wait for Lambda to take it, set the
// variables that change per deployment. The stack owns everything else.
type Functions interface {
	Release(ctx context.Context, name, bucket, key, release string, env map[string]string, healthPath, secret string) (string, error)
	// Exists reports whether the function has been created yet.
	Exists(ctx context.Context, name string) (bool, error)
	// UpdateCode points the function at a zip in S3 and waits until Lambda
	// has taken it (seconds for a zip).
	UpdateCode(ctx context.Context, name, bucket, key string) error
	// SetEnv merges variables into the function's environment and waits
	// for the update. Existing keys not in env are kept.
	SetEnv(ctx context.Context, name string, env map[string]string) error
	// Invoke calls the function with a JSON payload and returns its response.
	Invoke(ctx context.Context, name string, payload []byte) ([]byte, error)
}

type functionClient struct{ c *lambda.Client }

func (f *functionClient) Exists(ctx context.Context, name string) (bool, error) {
	_, err := f.c.GetFunctionConfiguration(ctx, &lambda.GetFunctionConfigurationInput{FunctionName: aws.String(name)})
	if err != nil {
		if isMissingFunction(err) {
			return false, nil
		}
		return false, err
	}
	return true, nil
}

func (f *functionClient) UpdateCode(ctx context.Context, name, bucket, key string) error {
	if err := f.waitIdle(ctx, name); err != nil {
		return err
	}
	_, err := f.c.UpdateFunctionCode(ctx, &lambda.UpdateFunctionCodeInput{FunctionName: aws.String(name), S3Bucket: aws.String(bucket), S3Key: aws.String(key)})
	if err != nil {
		return err
	}
	return f.waitIdle(ctx, name)
}

func (f *functionClient) SetEnv(ctx context.Context, name string, env map[string]string) error {
	if err := f.waitIdle(ctx, name); err != nil {
		return err
	}
	cur, err := f.c.GetFunctionConfiguration(ctx, &lambda.GetFunctionConfigurationInput{FunctionName: aws.String(name)})
	if err != nil {
		return err
	}
	merged := map[string]string{}
	if cur.Environment != nil {
		for k, v := range cur.Environment.Variables {
			merged[k] = v
		}
	}
	for k, v := range env {
		merged[k] = v
	}
	_, err = f.c.UpdateFunctionConfiguration(ctx, &lambda.UpdateFunctionConfigurationInput{FunctionName: aws.String(name), Environment: &lambdatypes.Environment{Variables: merged}})
	if err != nil {
		return err
	}
	return f.waitIdle(ctx, name)
}

func (f *functionClient) Invoke(ctx context.Context, name string, payload []byte) ([]byte, error) {
	out, err := f.c.Invoke(ctx, &lambda.InvokeInput{FunctionName: aws.String(name), Payload: payload})
	if err != nil {
		return nil, err
	}
	if out.FunctionError != nil {
		return out.Payload, errors.New("function error: " + aws.ToString(out.FunctionError))
	}
	return out.Payload, nil
}

// waitIdle blocks until the function's last update has finished (or
// failed), so two changes never race Lambda's one-update-at-a-time rule.
func (f *functionClient) waitIdle(ctx context.Context, name string) error {
	deadline := time.Now().Add(3 * time.Minute)
	for {
		out, err := f.c.GetFunctionConfiguration(ctx, &lambda.GetFunctionConfigurationInput{FunctionName: aws.String(name)})
		if err != nil {
			return err
		}
		switch out.LastUpdateStatus {
		case lambdatypes.LastUpdateStatusFailed:
			return errors.New("the last change to the function failed: " + aws.ToString(out.LastUpdateStatusReason))
		case lambdatypes.LastUpdateStatusInProgress:
		default:
			if out.State != lambdatypes.StatePending {
				return nil
			}
		}
		if time.Now().After(deadline) {
			return errors.New("the function did not finish updating in three minutes")
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Second):
		}
	}
}

func isMissingFunction(err error) bool {
	return strings.Contains(err.Error(), "ResourceNotFoundException") || strings.Contains(err.Error(), "Function not found")
}
