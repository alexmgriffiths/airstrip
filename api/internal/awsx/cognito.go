package awsx

import (
	"context"
	"errors"
	"slices"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/cognitoidentityprovider"
	cip "github.com/aws/aws-sdk-go-v2/service/cognitoidentityprovider/types"
)

// Auth manages the Cognito user pool the ALB uses to put Google sign-in in
// front of apps that ask for it. The pool and its hosted domain come from
// CDK; the Google identity provider and the app client are created here at
// runtime so the Google client secret never appears in a template.
type Auth interface {
	EnsureGoogleProvider(ctx context.Context, poolID, clientID, clientSecret string) error
	// EnsureClient returns the id of the pool's app client, creating it with
	// the given initial callback URL if it does not exist.
	EnsureClient(ctx context.Context, poolID, name, initialCallback string) (string, error)
	// SetCallback adds or removes one callback URL on the app client.
	SetCallback(ctx context.Context, poolID, clientID, url string, present bool) error
}

const clientName = "runway-apps"

type authClient struct {
	c *cognitoidentityprovider.Client
}

func (a *authClient) EnsureGoogleProvider(ctx context.Context, poolID, clientID, clientSecret string) error {
	details := map[string]string{
		"client_id":        clientID,
		"client_secret":    clientSecret,
		"authorize_scopes": "openid email profile",
	}
	mapping := map[string]string{"email": "email", "username": "sub", "name": "name"}
	_, err := a.c.DescribeIdentityProvider(ctx, &cognitoidentityprovider.DescribeIdentityProviderInput{
		UserPoolId: aws.String(poolID), ProviderName: aws.String("Google"),
	})
	if err == nil {
		_, err = a.c.UpdateIdentityProvider(ctx, &cognitoidentityprovider.UpdateIdentityProviderInput{
			UserPoolId: aws.String(poolID), ProviderName: aws.String("Google"),
			ProviderDetails: details, AttributeMapping: mapping,
		})
		return err
	}
	var nf *cip.ResourceNotFoundException
	if !errors.As(err, &nf) {
		return err
	}
	_, err = a.c.CreateIdentityProvider(ctx, &cognitoidentityprovider.CreateIdentityProviderInput{
		UserPoolId: aws.String(poolID), ProviderName: aws.String("Google"), ProviderType: cip.IdentityProviderTypeTypeGoogle,
		ProviderDetails: details, AttributeMapping: mapping,
	})
	return err
}

func (a *authClient) EnsureClient(ctx context.Context, poolID, name, initialCallback string) (string, error) {
	if name == "" {
		name = clientName
	}
	list, err := a.c.ListUserPoolClients(ctx, &cognitoidentityprovider.ListUserPoolClientsInput{UserPoolId: aws.String(poolID), MaxResults: aws.Int32(60)})
	if err != nil {
		return "", err
	}
	for _, c := range list.UserPoolClients {
		if aws.ToString(c.ClientName) == name {
			return aws.ToString(c.ClientId), nil
		}
	}
	out, err := a.c.CreateUserPoolClient(ctx, &cognitoidentityprovider.CreateUserPoolClientInput{
		UserPoolId:                      aws.String(poolID),
		ClientName:                      aws.String(name),
		GenerateSecret:                  true,
		AllowedOAuthFlowsUserPoolClient: true,
		AllowedOAuthFlows:               []cip.OAuthFlowType{cip.OAuthFlowTypeCode},
		AllowedOAuthScopes:              []string{"openid", "email", "profile"},
		SupportedIdentityProviders:      []string{"Google"},
		CallbackURLs:                    []string{initialCallback},
		PreventUserExistenceErrors:      cip.PreventUserExistenceErrorTypesEnabled,
	})
	if err != nil {
		return "", err
	}
	return aws.ToString(out.UserPoolClient.ClientId), nil
}

// SetCallback re-sends the whole client definition, because
// UpdateUserPoolClient resets any field it is not given.
func (a *authClient) SetCallback(ctx context.Context, poolID, clientID, url string, present bool) error {
	d, err := a.c.DescribeUserPoolClient(ctx, &cognitoidentityprovider.DescribeUserPoolClientInput{UserPoolId: aws.String(poolID), ClientId: aws.String(clientID)})
	if err != nil {
		return err
	}
	c := d.UserPoolClient
	urls := slices.DeleteFunc(slices.Clone(c.CallbackURLs), func(u string) bool { return u == url })
	if present {
		urls = append(urls, url)
	}
	if len(urls) == 0 {
		return errors.New("refusing to remove the last callback URL")
	}
	_, err = a.c.UpdateUserPoolClient(ctx, &cognitoidentityprovider.UpdateUserPoolClientInput{
		UserPoolId:                      aws.String(poolID),
		ClientId:                        aws.String(clientID),
		ClientName:                      c.ClientName,
		AllowedOAuthFlowsUserPoolClient: aws.ToBool(c.AllowedOAuthFlowsUserPoolClient),
		AllowedOAuthFlows:               c.AllowedOAuthFlows,
		AllowedOAuthScopes:              c.AllowedOAuthScopes,
		SupportedIdentityProviders:      c.SupportedIdentityProviders,
		CallbackURLs:                    urls,
		LogoutURLs:                      c.LogoutURLs,
		ExplicitAuthFlows:               c.ExplicitAuthFlows,
		PreventUserExistenceErrors:      c.PreventUserExistenceErrors,
		RefreshTokenValidity:            c.RefreshTokenValidity,
		AccessTokenValidity:             c.AccessTokenValidity,
		IdTokenValidity:                 c.IdTokenValidity,
		TokenValidityUnits:              c.TokenValidityUnits,
	})
	return err
}
