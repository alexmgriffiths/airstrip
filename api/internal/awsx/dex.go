package awsx

import (
	"context"
	"fmt"

	dexapi "github.com/dexidp/dex/api/v2"
	"go.opentelemetry.io/contrib/instrumentation/google.golang.org/grpc/otelgrpc"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
)

// Auth manages the single OAuth client that the self-hosted Dex OIDC broker
// exposes to gated apps. Dex sits between the ALB's authenticate-oidc action
// and Google: Google sees exactly one redirect URI (Dex's), while every gated
// app's per-host ALB callback is a redirect URI on this one Dex client. The
// control plane keeps that redirect-URI list in sync with its app table over
// Dex's gRPC API, which is reachable only from the control plane's security
// group inside the VPC (so the connection is plaintext).
type Auth interface {
	// EnsureClient creates the shared Dex client with the given id, secret,
	// name and redirect URIs, or updates the redirect URIs if it exists.
	EnsureClient(ctx context.Context, id, secret, name string, redirectURIs []string) error
	// SetRedirectURIs replaces the redirect-URI list on the shared client.
	SetRedirectURIs(ctx context.Context, id string, redirectURIs []string) error
}

type dexClient struct {
	c dexapi.DexClient
}

// NewDexAuth dials Dex's gRPC API. The endpoint is host:port, plaintext,
// reachable only over the private network.
func NewDexAuth(endpoint string) (Auth, error) {
	conn, err := grpc.NewClient(endpoint, grpc.WithTransportCredentials(insecure.NewCredentials()), grpc.WithStatsHandler(otelgrpc.NewClientHandler()))
	if err != nil {
		return nil, fmt.Errorf("dial dex grpc %q: %w", endpoint, err)
	}
	return &dexClient{c: dexapi.NewDexClient(conn)}, nil
}

func (d *dexClient) EnsureClient(ctx context.Context, id, secret, name string, redirectURIs []string) error {
	resp, err := d.c.CreateClient(ctx, &dexapi.CreateClientReq{
		Client: &dexapi.Client{
			Id:           id,
			Secret:       secret,
			Name:         name,
			RedirectUris: redirectURIs,
		},
	})
	if err != nil {
		return fmt.Errorf("dex create client: %w", err)
	}
	// Dex signals an existing client by a response flag, not a gRPC error.
	if resp.GetAlreadyExists() {
		return d.SetRedirectURIs(ctx, id, redirectURIs)
	}
	return nil
}

func (d *dexClient) SetRedirectURIs(ctx context.Context, id string, redirectURIs []string) error {
	if len(redirectURIs) == 0 {
		// Dex treats an empty list as "no change", so there is nothing to do
		// and nothing that could clear the list anyway.
		return nil
	}
	if _, err := d.c.UpdateClient(ctx, &dexapi.UpdateClientReq{
		Id:           id,
		RedirectUris: redirectURIs,
	}); err != nil {
		return fmt.Errorf("dex update client: %w", err)
	}
	return nil
}
