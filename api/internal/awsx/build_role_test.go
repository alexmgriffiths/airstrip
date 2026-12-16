package awsx

import (
	"encoding/json"
	"path"
	"testing"
	"time"
)

func TestBuildRoleCannotCrossTenantOrMutatePlatform(t *testing.T) {
	policy, err := scopedBuildPolicy("us-east-1", "123456789012", "airstrip", "app-a", "/airstrip/build-token/one", "/airstrip/build-token/one-vars/*", "cache", "sites", "/airstrip/pooler/ca", time.Date(2026, 9, 6, 13, 0, 0, 0, time.UTC), "one")
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Statement []struct {
			Action, Resource []string
			Condition        map[string]json.RawMessage
		}
	}
	if err := json.Unmarshal([]byte(policy), &doc); err != nil {
		t.Fatal(err)
	}
	allows := func(action, resource string) bool {
		for _, s := range doc.Statement {
			for _, a := range s.Action {
				if a != action {
					continue
				}
				for _, r := range s.Resource {
					if ok, _ := path.Match(r, resource); ok {
						return true
					}
				}
			}
		}
		return false
	}
	ecr := "arn:aws:ecr:us-east-1:123456789012:repository/airstrip/"
	ssm := "arn:aws:ssm:us-east-1:123456789012:parameter/airstrip/build-token/"
	for _, tc := range []struct {
		action, resource string
		want             bool
	}{
		{"ecr:PutImage", ecr + "app-a", true}, {"ecr:PutImage", ecr + "app-b", false}, {"ecr:PutImage", ecr + "mirror", false}, {"ecr:PutImage", ecr + "control-plane", false}, {"ecr:BatchGetImage", ecr + "mirror", true},
		{"ssm:GetParameters", ssm + "one", true}, {"ssm:GetParameters", ssm + "two", false}, {"ssm:GetParameters", ssm + "one-vars/PUBLIC_KEY", true}, {"ssm:GetParameters", ssm + "two-vars/SECRET", false},
		{"s3:PutObject", "arn:aws:s3:::sites/_platform/wrapper", false}, {"s3:GetObject", "arn:aws:s3:::sites/_platform/wrapper", true}, {"s3:PutObject", "arn:aws:s3:::sites/app-b/manifest", false},
		{"s3:PutObject", "arn:aws:s3:::cache/app-b/v2/deps-hash.tar", false}, {"s3:GetObject", "arn:aws:s3:::cache/deps-hash.tar", false},
	} {
		if got := allows(tc.action, tc.resource); got != tc.want {
			t.Errorf("%s %s = %t", tc.action, tc.resource, got)
		}
	}
	for _, s := range doc.Statement {
		if s.Condition["DateLessThan"] == nil {
			t.Fatal("build credentials must expire even if cleanup is interrupted")
		}
	}
}
