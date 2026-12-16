package awsx

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/lambda"
)

func TestReleaseRetryKeepsPublishedAliasImmutable(t *testing.T) {
	permissions := map[string]map[string]any{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == "GET" && strings.Contains(r.URL.Path, "/aliases/"):
			_, _ = w.Write([]byte(`{"Name":"rrelease","FunctionVersion":"7"}`))
		case r.Method == "GET" && strings.HasSuffix(r.URL.Path, "/url"):
			if r.URL.Query().Get("Qualifier") != "rrelease" {
				t.Error("URL must be qualified by release")
			}
			_, _ = w.Write([]byte(`{"FunctionUrl":"https://candidate.lambda-url.us-east-1.on.aws/"}`))
		case r.Method == "POST" && strings.HasSuffix(r.URL.Path, "/policy"):
			if r.URL.Query().Get("Qualifier") != "rrelease" {
				t.Error("permission must be qualified by release")
			}
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			permissions[body["Action"].(string)] = body
			_, _ = w.Write([]byte(`{"Statement":"{}"}`))
		default:
			t.Errorf("retry mutated published code/alias: %s %s", r.Method, r.URL.Path)
			w.WriteHeader(500)
		}
	}))
	defer server.Close()
	client := lambda.NewFromConfig(aws.Config{Region: "us-east-1", Credentials: aws.AnonymousCredentials{}}, func(o *lambda.Options) { o.BaseEndpoint = aws.String(server.URL) })
	f := &functionClient{c: client}
	host, err := f.Release(context.Background(), "app-server", "sites", "candidate.zip", "rrelease", map[string]string{"NEW": "value"}, "", "")
	if err != nil || host != "candidate.lambda-url.us-east-1.on.aws" {
		t.Fatalf("release: %s %v", host, err)
	}
	if len(permissions) != 2 || permissions["lambda:InvokeFunction"]["InvokedViaFunctionUrl"] != true || permissions["lambda:InvokeFunctionUrl"]["FunctionUrlAuthType"] != "NONE" {
		t.Fatalf("URL policy: %+v", permissions)
	}
}

func TestReleaseHealthUsesOriginKey(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("x-origin-verify") != "this-app-key" || r.URL.Path != "/health" {
			t.Error("incorrect candidate probe")
			w.WriteHeader(403)
			return
		}
		w.WriteHeader(204)
	}))
	defer server.Close()
	if err := probeRelease(context.Background(), server.URL, "/health", "this-app-key"); err != nil {
		t.Fatal(err)
	}
}
