package client

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/equinor/radix-cli/pkg/auth"
	"github.com/equinor/radix-cli/pkg/config"
	"github.com/equinor/radix-cli/pkg/flagnames"
	"github.com/spf13/cobra"
	"github.com/stretchr/testify/require"
)

func TestGetEndpoint(t *testing.T) {
	tests := map[string]struct {
		service, env, context, cluster, endpoint string
		wantError                                bool
	}{
		"local API":                  {service: "server-radix-api", context: config.ContextRadixDev, endpoint: "api.127-0-0-1.nip.io"},
		"local scanner unsupported":  {service: "server-radix-vulnerability-scanner-api", context: config.ContextRadixDev, wantError: true},
		"local cluster override":     {service: "server-radix-api", context: config.ContextRadixDev, cluster: "c2", wantError: true},
		"local environment override": {service: "server-radix-api", context: config.ContextRadixDev, env: "prod", wantError: true},
		"production":                 {service: "server-radix-api", context: config.ContextPlatform, endpoint: "server-radix-api-prod.radix.equinor.com"},
		"development cluster":        {service: "server-radix-api", context: config.ContextDevelopment, cluster: "c1", endpoint: "server-radix-api-qa.c1.dev.radix.equinor.com"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			endpoint, err := getEndpoint(tt.service, tt.env, tt.context, tt.cluster)
			if tt.wantError {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			require.Equal(t, tt.endpoint, endpoint)
		})
	}
}

func TestContextOverrideSelectsLocalAuth(t *testing.T) {
	cmd := &cobra.Command{}
	cmd.Flags().String("context", config.ContextRadixDev, "")
	cmd.Flags().String(flagnames.Cluster, "", "")
	cmd.Flags().String(flagnames.ApiEnvironment, "", "")
	cmd.Flags().Bool(flagnames.TokenStdin, false, "")
	cmd.Flags().Bool(flagnames.TokenEnvironment, false, "")
	contextName, _, _ := getContextClusterApiEnvironment(cmd, &config.RadixConfig{
		CustomConfig: &config.CustomConfig{Context: config.ContextPlatform},
	})
	require.Equal(t, config.ContextRadixDev, contextName)
	writer, err := getAuthWriter(cmd, contextName)
	require.NoError(t, err)
	adapter, ok := writer.(*clientAuthWriterAdapter)
	require.True(t, ok)
	require.IsType(t, &auth.Local{}, adapter.provider)
}

func TestLocalLoginAndLogoutKeepAzureSession(t *testing.T) {
	dir := t.TempDir()
	oldDir, oldFile := config.RadixConfigDir, config.RadixConfigFileFullName
	config.RadixConfigDir = dir
	config.RadixConfigFileFullName = filepath.Join(dir, "config")
	t.Cleanup(func() {
		config.RadixConfigDir, config.RadixConfigFileFullName = oldDir, oldFile
	})
	require.True(t, config.IsValidContext(config.ContextRadixDev))
	require.NoError(t, config.Save(&config.RadixConfig{CustomConfig: &config.CustomConfig{Context: config.ContextRadixDev}}))
	azureFile := filepath.Join(dir, "auth.json")
	localFile := filepath.Join(dir, "radix-dev-auth.json")
	require.NoError(t, os.WriteFile(azureFile, []byte("azure session"), 0600))
	require.NoError(t, os.WriteFile(localFile, []byte("local session"), 0600))

	err := LoginCommand(context.Background(), false, true, false, "", "", "")
	require.ErrorContains(t, err, "azure authentication options")
	require.NoError(t, LogoutCommand())
	_, err = os.Stat(localFile)
	require.ErrorIs(t, err, os.ErrNotExist)
	azure, err := os.ReadFile(azureFile)
	require.NoError(t, err)
	require.Equal(t, "azure session", string(azure))
}
