package cli

import (
	"fmt"
	"io"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
	"github.com/spf13/viper"

	localregistry "github.com/nivekalara237/local-registry"
)

func newConfigCmd() *cobra.Command {
	v := viper.New()
	cmd := &cobra.Command{
		Use:   "config",
		Short: "Print the effective configuration and where each value comes from",
		Long: `Resolve the configuration exactly as 'serve' would (flags, environment, configuration
file, defaults), validate it, and print each setting with its source. No secret is printed:
for the upload token, only whether it is set and its token_id, as written in the audit log;
for auth.type basic, only the user names; for auth.type oauth2, the trusted issuers.
` + configHelp,
		Example: `  local-registry config --config /etc/local-registry/config.yaml
  LOCAL_REGISTRY_PORT=9000 local-registry config --asset-path /srv/registry`,
		Args: noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			a, err := loadConfig(v, cmd.Flags(), cmd.ErrOrStderr())
			if err != nil {
				return err
			}
			printConfig(cmd.OutOrStdout(), v, cmd.Flags(), a)
			return nil
		},
	}
	addFlags(cmd.Flags())
	return cmd
}

// configPath is the configuration file in use, expanded as loadConfig expanded it.
func configPath(v *viper.Viper) string {
	p, _ := expandPath(v.GetString("config"))
	return p
}

func printConfig(w io.Writer, v *viper.Viper, fs *pflag.FlagSet, a arguments) {
	token := "not set: upload disabled"
	switch {
	case a.uploadToken != "" && a.generateToken:
		token = "set (token_id " + localregistry.TokenID(a.uploadToken) + "); generation skipped"
	case a.uploadToken != "":
		token = "set (token_id " + localregistry.TokenID(a.uploadToken) + ")"
	case a.generateToken:
		token = "generated at startup, printed on stdout only"
	}
	rows := [][2]string{
		{"config", configPath(v)},
		{"asset-path", a.absAsset},
		{"address", a.addr},
		{"port", fmt.Sprint(a.port)},
		{"tls-cert", a.tlsCert},
		{"tls-key", a.tlsKey},
		{"max-upload-mb", fmt.Sprint(a.maxUploadMB)},
		{"max-version-mb", fmt.Sprint(a.maxVersionMB)},
		{"max-version-files", fmt.Sprint(a.maxVersionFiles)},
		{"max-staging-mb", fmt.Sprint(a.maxStagingMB)},
		{"min-free-mb", fmt.Sprint(a.minFreeMB)},
		{"staging-ttl", a.stagingTTL.String()},
		{"upload-part-mb", fmt.Sprint(a.uploadPartMB)},
		{"max-chunked-upload-mb", fmt.Sprint(a.maxChunkedUploadMB)},
		{"max-upload-sessions", fmt.Sprint(a.maxUploadSessions)},
		{"upload-session-ttl", a.uploadSessionTTL.String()},
		{"audit-log", a.auditLog},
		{"public-url", a.publicURL},
		{"disable-generate-token", fmt.Sprint(!a.generateToken)},
		{tokenKey, token},
		{"debug", fmt.Sprint(a.debug)},
		{"anonymous-read", fmt.Sprint(!a.protectReads)},
		{"storage-type", a.storage.stype},
		{"storage-staging", a.storage.staging},
		{"storage-bucket", a.storage.bucket},
		{"storage-prefix", a.storage.prefix},
		{"storage-cache-ttl", a.storage.cacheTTL.String()},
		{"storage-downloads", a.storage.downloads},
		{"storage-signed-url-ttl", a.storage.signedTTL.String()},
		{"storage-s3-region", a.storage.s3.region},
		{"storage-s3-endpoint", a.storage.s3.endpoint},
		{"storage-s3-public-endpoint", a.storage.s3.publicEndpoint},
		{"storage-s3-path-style", fmt.Sprint(a.storage.s3.pathStyle)},
		{"disable-ui", fmt.Sprint(a.ui.disabled)},
		{"ui.enable", fmt.Sprint(a.ui.enable)},
		{"ui.host", a.ui.host},
		{"ui.port", fmt.Sprint(a.ui.port)},
		{"ui.base-path", displayBasePath(a.ui.basePath)},
		{"ui.public-url", a.ui.publicURL},
		{"ui.api-url", a.ui.apiURL},
		{"cors.allowed-origins", strings.Join(a.corsOrigins, ",")},
	}
	// The source of the token may be auth.token.value, which source() does not know.
	sources := map[string]string{}
	if a.tokenSource != "" {
		sources[tokenKey] = a.tokenSource
	}
	for _, row := range authRows(v, a) {
		rows = append(rows, [2]string{row[0], row[1]})
		sources[row[0]] = row[2]
	}
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "SETTING\tVALUE\tSOURCE")
	for _, r := range rows {
		val := r[1]
		if val == "" {
			val = "-"
		}
		src, ok := sources[r[0]]
		if !ok {
			src = source(v, fs, r[0])
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\n", r[0], val, src)
	}
	mode := "server-only"
	if a.ui.active {
		mode = "with-ui"
	}
	fmt.Fprintf(tw, "mode\t%s\t%s\n", mode, a.ui.reason)
	tw.Flush()
}
