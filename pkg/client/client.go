package client

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	radixapi "github.com/equinor/radix-cli/generated/radixapi/client"
	vulnscanapi "github.com/equinor/radix-cli/generated/vulnscanapi/client"
	"github.com/equinor/radix-cli/pkg/auth"
	"github.com/equinor/radix-cli/pkg/client/consumer"
	radixconfig "github.com/equinor/radix-cli/pkg/config"
	"github.com/equinor/radix-cli/pkg/flagnames"
	"github.com/go-openapi/runtime"
	httptransport "github.com/go-openapi/runtime/client"
	"github.com/go-openapi/strfmt"
	"github.com/spf13/cobra"
)

const (
	// TokenEnvironmentName Name of environment variable to load token from
	TokenEnvironmentName = "APP_SERVICE_ACCOUNT_TOKEN"
)

// GetRadixApiForCommand Gets radixapi for command
func GetRadixApiForCommand(cmd *cobra.Command) (*radixapi.Radixapi, error) {
	radixConfig, err := radixconfig.GetRadixConfig()
	if err != nil {
		return nil, err
	}
	context, cluster, apiEnvironment := getContextClusterApiEnvironment(cmd, radixConfig)
	endpoint, err := getEndpoint("server-radix-api", apiEnvironment, context, cluster)
	if err != nil {
		return nil, err
	}
	authWriter, err := getAuthWriter(cmd, context)
	if err != nil {
		return nil, err
	}
	verboseOutput, _ := cmd.Flags().GetBool(flagnames.Verbose)
	transport := getTransport(endpoint, authWriter, verboseOutput)
	transport.Consumers[consumer.ContentTypeEventStream] = consumer.NewEventSourceConsumer()
	silenceError, _ := cmd.Flags().GetBool(flagnames.SilenceError)
	cmd.SilenceErrors = silenceError
	return radixapi.New(transport, strfmt.Default), nil
}

// GetVulnerabilityScanApiForCommand Gets radixapi for command
func GetVulnerabilityScanApiForCommand(cmd *cobra.Command) (*vulnscanapi.Vulnscanapi, error) {
	radixConfig, err := radixconfig.GetRadixConfig()
	if err != nil {
		return nil, err
	}
	context, cluster, apiEnvironment := getContextClusterApiEnvironment(cmd, radixConfig)
	endpoint, err := getEndpoint("server-radix-vulnerability-scanner-api", apiEnvironment, context, cluster)
	if err != nil {
		return nil, err
	}
	authWriter, err := getAuthWriter(cmd, context)
	if err != nil {
		return nil, err
	}
	verboseOutput, _ := cmd.Flags().GetBool(flagnames.Verbose)
	transport := getTransport(endpoint, authWriter, verboseOutput)
	return vulnscanapi.New(transport, strfmt.Default), nil
}

func getContextClusterApiEnvironment(cmd *cobra.Command, config *radixconfig.RadixConfig) (string, string, string) {
	context, _ := cmd.Flags().GetString("context")
	cluster, _ := cmd.Flags().GetString(flagnames.Cluster)
	apiEnvironment, _ := cmd.Flags().GetString(flagnames.ApiEnvironment)

	if strings.TrimSpace(context) == "" {
		context = config.CustomConfig.Context
	}
	return context, cluster, apiEnvironment
}

func getEndpoint(service, env, context, cluster string) (string, error) {
	if context == radixconfig.ContextRadixDev {
		return getLocalEndpoint(service, env, cluster)
	}
	zoneDomain, defaultEnv, err := getPatternForContext(context)
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(env) == "" {
		env = defaultEnv
	}

	if cluster != "" {
		return fmt.Sprintf("%s-%s.%s.%sradix.equinor.com", service, env, cluster, zoneDomain), nil
	}

	return fmt.Sprintf("%s-%s.%sradix.equinor.com", service, env, zoneDomain), nil
}

func getTransport(endpoint string, authWriter runtime.ClientAuthInfoWriter, verbose bool) *httptransport.Runtime {
	transport := httptransport.New(endpoint, "/api/v1", []string{"https"})
	transport.DefaultAuthentication = authWriter
	transport.Debug = verbose
	return transport
}

func getAuthWriter(cmd *cobra.Command, contextName string) (runtime.ClientAuthInfoWriter, error) {
	token, err := getTokenFromFlagSet(cmd)
	if err != nil {
		return nil, err
	}

	if token != nil && *token != "" {
		return httptransport.BearerToken(*token), nil
	}

	if contextName == radixconfig.ContextRadixDev {
		return &clientAuthWriterAdapter{provider: auth.NewLocal()}, nil
	}

	provider, err := getAuthProvider()
	if err != nil {
		return nil, err
	}

	return &clientAuthWriterAdapter{provider: provider}, nil
}

type clientAuthWriterAdapter struct {
	provider auth.GetAccessTokener
}

func (a *clientAuthWriterAdapter) AuthenticateRequest(r runtime.ClientRequest, _ strfmt.Registry) error {
	token, err := a.provider.GetAccessToken(context.Background(), auth.RadixAPIScopes)
	if err != nil {
		return err
	}

	return r.SetHeaderParam(runtime.HeaderAuthorization, "Bearer "+token.Token)
}

// LoginCommand Login radixapi for command
func LoginCommand(ctx context.Context, useInteractiveLogin, useDeviceCode, useGithubCredentials bool, azureClientId, federatedTokenFile, azureClientSecret string) error {
	radixConfig, err := radixconfig.GetRadixConfig()
	if err != nil {
		return err
	}
	contextName := radixConfig.CustomConfig.Context
	if contextName == radixconfig.ContextRadixDev {
		return loginLocal(ctx, useDeviceCode, useGithubCredentials, azureClientId, federatedTokenFile, azureClientSecret)
	}
	provider, err := getAuthProvider()
	if err != nil {
		return err
	}
	return provider.Login(ctx, useInteractiveLogin, useDeviceCode, useGithubCredentials, azureClientId, federatedTokenFile, azureClientSecret)
}

// LogoutCommand Logout command
func LogoutCommand() error {
	radixConfig, err := radixconfig.GetRadixConfig()
	if err != nil {
		return err
	}
	if radixConfig.CustomConfig.Context == radixconfig.ContextRadixDev {
		return auth.NewLocal().Logout()
	}
	provider, err := getAuthProvider()
	if err != nil {
		return err
	}
	return provider.Logout()
}

func getAuthProvider() (auth.Provider, error) {
	provider, err := auth.New()
	if err != nil {
		return nil, err
	}
	return provider, nil
}

func getPatternForContext(context string) (string, string, error) {
	switch context {
	case radixconfig.ContextDevelopment:
		return "dev.", "qa", nil
	case radixconfig.ContextPlayground:
		return "playground.", "prod", nil
	case radixconfig.ContextPlatform2:
		return "c2.", "prod", nil
	case radixconfig.ContextPlatform3:
		return "c3.", "prod", nil
	case radixconfig.ContextProduction, radixconfig.ContextPlatform:
		return "", "prod", nil
	default:
		return "", "", fmt.Errorf("context %s is not a valid context. Valid options: %s", context, strings.Join(radixconfig.ValidContexts, ", "))
	}
}

func getTokenFromFlagSet(cmd *cobra.Command) (*string, error) {
	var token string
	tokenFromStdIn, _ := cmd.Flags().GetBool(flagnames.TokenStdin)
	tokenFromEnvironment, _ := cmd.Flags().GetBool(flagnames.TokenEnvironment)

	if tokenFromStdIn && tokenFromEnvironment {
		return nil, errors.New("`token-stdin` and `token-environment` cannot both be set")
	}

	if tokenFromStdIn {
		contents, err := io.ReadAll(cmd.InOrStdin())
		if err != nil {
			return nil, err
		}

		token = strings.TrimSuffix(string(contents), "\n")
		token = strings.TrimSuffix(token, "\r")
	} else if tokenFromEnvironment {
		token = os.Getenv(TokenEnvironmentName)
		if strings.EqualFold(token, "") {
			return nil, fmt.Errorf("environment variable `%s` should be set", TokenEnvironmentName)
		}
	}

	return &token, nil
}
