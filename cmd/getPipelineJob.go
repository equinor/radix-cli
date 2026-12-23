// Copyright © 2026
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package cmd

import (
	"errors"

	"github.com/equinor/radix-cli/generated/radixapi/client/pipeline_job"
	"github.com/equinor/radix-cli/pkg/client"
	"github.com/equinor/radix-cli/pkg/config"
	"github.com/equinor/radix-cli/pkg/flagnames"
	"github.com/equinor/radix-cli/pkg/utils/completion"
	"github.com/spf13/cobra"
)

var getPipelineJobCmd = &cobra.Command{
	Use:   "pipeline-job",
	Short: "Gets pipeline jobs for a given application",
	Long:  `Gets pipeline jobs for a given application.`,
	Example: `  # Get pipeline jobs for an application radix-test
  rx get pipeline-job --application radix-test`,
	RunE: func(cmd *cobra.Command, args []string) error {
		appName, err := config.GetAppNameFromConfigOrFromParameter(cmd, flagnames.Application)
		if err != nil {
			return err
		}
		if appName == "" {
			return errors.New("application name is required field")
		}

		cmd.SilenceUsage = true

		apiClient, err := client.GetRadixApiForCommand(cmd)
		if err != nil {
			return err
		}

		params := pipeline_job.NewGetApplicationJobsParams()
		params.WithAppName(appName)
		resp, err := apiClient.PipelineJob.GetApplicationJobs(params, nil)
		if err != nil {
			return err
		}
		printPayload(resp.Payload)
		return nil
	},
}

func init() {
	getCmd.AddCommand(getPipelineJobCmd)
	getPipelineJobCmd.Flags().StringP(flagnames.Application, "a", "", "Name of the application")
	_ = getPipelineJobCmd.RegisterFlagCompletionFunc(flagnames.Application, completion.ApplicationCompletion)
	setContextSpecificPersistentFlags(getPipelineJobCmd)
}
