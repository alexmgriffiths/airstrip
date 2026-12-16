package awsx

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/codebuild"
	"github.com/aws/aws-sdk-go-v2/service/iam"
	iamtypes "github.com/aws/aws-sdk-go-v2/service/iam/types"
)

var buildSlug = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{1,60}$`)

// Each CodeBuild VM receives only this build's permissions. In particular,
// customer install scripts never receive the project's shared credentials.
func (b *buildClient) buildRole(ctx context.Context, project string, env map[string]string, token string) (string, error) {
	out, err := b.c.BatchGetProjects(ctx, &codebuild.BatchGetProjectsInput{Names: []string{project}})
	if err != nil {
		return "", err
	}
	if len(out.Projects) != 1 {
		return "", errors.New("build project not found")
	}
	p := out.Projects[0]
	parts := strings.Split(aws.ToString(p.Arn), ":")
	if len(parts) != 6 || !buildSlug.MatchString(env["APP_SLUG"]) {
		return "", errors.New("invalid build scope")
	}
	settings := map[string]string{}
	if p.Environment != nil {
		for _, v := range p.Environment.EnvironmentVariables {
			settings[aws.ToString(v.Name)] = aws.ToString(v.Value)
		}
	}
	platform := settings["PLATFORM"]
	if !buildSlug.MatchString(platform) {
		return "", errors.New("invalid platform build scope")
	}
	id := env["BUILD_IDENTITY"]
	if !regexp.MustCompile(`^[a-f0-9]{32}$`).MatchString(id) {
		return "", errors.New("build identity is required")
	}
	name := platform + "-build-" + id
	arn := "arn:aws:iam::" + parts[4] + ":role/" + platform + "/build/" + name
	trust, _ := json.Marshal(map[string]any{"Version": "2012-10-17", "Statement": []any{map[string]any{
		"Effect": "Allow", "Principal": map[string]string{"Service": "codebuild.amazonaws.com"}, "Action": "sts:AssumeRole",
		"Condition": map[string]any{"StringEquals": map[string]string{"aws:SourceAccount": parts[4], "aws:SourceArn": aws.ToString(p.Arn)}},
	}}})
	_, err = b.iam.CreateRole(ctx, &iam.CreateRoleInput{RoleName: aws.String(name), Path: aws.String("/" + platform + "/build/"), AssumeRolePolicyDocument: aws.String(string(trust))})
	var exists *iamtypes.EntityAlreadyExistsException
	if err != nil && !errors.As(err, &exists) {
		return "", err
	}
	policy, err := scopedBuildPolicy(parts[3], parts[4], platform, env["APP_SLUG"], token, token+"-vars/*", settings["BUILD_CACHE_BUCKET"], env["SITES_BUCKET"], settings["POOLER_CA_PARAM"], time.Now().Add(2*time.Hour), id)
	if err != nil {
		return "", err
	}
	_, err = b.iam.PutRolePolicy(ctx, &iam.PutRolePolicyInput{RoleName: aws.String(name), PolicyName: aws.String("build"), PolicyDocument: aws.String(policy)})
	if err != nil {
		return "", err
	}
	return arn, nil
}

func scopedBuildPolicy(region, account, platform, slug, token, vars, cache, sites, ca string, expires time.Time, id string) (string, error) {
	var statements []map[string]any
	add := func(actions []string, resources []string, condition map[string]any) {
		if condition == nil {
			condition = map[string]any{}
		}
		condition["DateLessThan"] = map[string]string{"aws:CurrentTime": expires.UTC().Format(time.RFC3339)}
		statements = append(statements, map[string]any{"Effect": "Allow", "Action": actions, "Resource": resources, "Condition": condition})
	}
	repo := "arn:aws:ecr:" + region + ":" + account + ":repository/" + platform + "/"
	add([]string{"ecr:GetAuthorizationToken"}, []string{"*"}, nil)
	add([]string{"ecr:BatchCheckLayerAvailability", "ecr:BatchGetImage", "ecr:GetDownloadUrlForLayer", "ecr:InitiateLayerUpload", "ecr:UploadLayerPart", "ecr:CompleteLayerUpload", "ecr:PutImage"}, []string{repo + slug}, nil)
	add([]string{"ecr:BatchGetImage", "ecr:GetDownloadUrlForLayer", "ecr:BatchCheckLayerAvailability"}, []string{repo + "mirror"}, nil)
	params := []string{}
	for _, p := range []string{token, vars, ca} {
		if p != "" {
			params = append(params, "arn:aws:ssm:"+region+":"+account+":parameter"+p)
		}
	}
	add([]string{"ssm:GetParameter", "ssm:GetParameters"}, params, nil)
	bucket := func(name string, prefix string, readOnly bool) {
		if name == "" {
			return
		}
		arn := "arn:aws:s3:::" + name
		add([]string{"s3:ListBucket"}, []string{arn}, map[string]any{"StringLike": map[string]any{"s3:prefix": []string{prefix, prefix + "/*"}}})
		actions := []string{"s3:GetObject"}
		if !readOnly {
			actions = append(actions, "s3:PutObject", "s3:DeleteObject", "s3:AbortMultipartUpload")
		}
		add(actions, []string{arn + "/" + prefix + "/*"}, nil)
	}
	bucket(cache, slug+"/v2", false)
	bucket(sites, slug, false)
	bucket(sites, "_platform", true)
	add([]string{"logs:CreateLogStream", "logs:PutLogEvents"}, []string{"arn:aws:logs:" + region + ":" + account + ":log-group:/codebuild/" + platform + "-*:log-stream:" + id + "*"}, nil)
	raw, err := json.Marshal(map[string]any{"Version": "2012-10-17", "Statement": statements})
	return string(raw), err
}

func (b *buildClient) deleteBuildRole(ctx context.Context, arn string) {
	_ = b.deleteBuildRoleChecked(ctx, arn)
}
func (b *buildClient) deleteBuildRoleChecked(ctx context.Context, arn string) error {
	if !strings.Contains(arn, "/build/") {
		return errors.New("refusing to delete a non-build role")
	}
	name := arn[strings.LastIndex(arn, "/")+1:]
	_, err := b.iam.DeleteRolePolicy(ctx, &iam.DeleteRolePolicyInput{RoleName: aws.String(name), PolicyName: aws.String("build")})
	var missing *iamtypes.NoSuchEntityException
	if err != nil && !errors.As(err, &missing) {
		return err
	}
	_, err = b.iam.DeleteRole(ctx, &iam.DeleteRoleInput{RoleName: aws.String(name)})
	if errors.As(err, &missing) {
		return nil
	}
	return err
}
