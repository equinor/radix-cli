package client

import (
	"context"
	"errors"
	"fmt"

	"github.com/equinor/radix-cli/pkg/auth"
)

func getLocalEndpoint(service, env, cluster string) (string, error) {
	if cluster != "" || env != "" {
		return "", errors.New("cluster and api-environment overrides are not supported for the radix-dev context")
	}
	if service != "server-radix-api" {
		return "", fmt.Errorf("%s is not available in the radix-dev context", service)
	}
	return "api.127-0-0-1.nip.io", nil
}

func loginLocal(ctx context.Context, useDeviceCode, useGithubCredentials bool, azureClientId, federatedTokenFile, azureClientSecret string) error {
	if useDeviceCode || useGithubCredentials || azureClientId != "" || federatedTokenFile != "" || azureClientSecret != "" {
		return errors.New("azure authentication options are not supported in the radix-dev context")
	}
	return auth.NewLocal().Login(ctx)
}
