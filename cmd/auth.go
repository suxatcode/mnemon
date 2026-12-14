package cmd

import (
	"encoding/json"
	"os"

	"github.com/spf13/cobra"
	"github.com/suxatcode/mnemon/internal/remoteapi"
	"github.com/suxatcode/mnemon/internal/remoteauth"
	"github.com/suxatcode/mnemon/internal/remoteclient"
)

var (
	authLoginDefault bool
	authLoginName    string
	authServer       string
	authCAFile       string
	authServerName   string
)

var authCmd = &cobra.Command{
	Use:   "auth",
	Short: "Manage remote Mnemon authentication",
}

var authLoginCmd = &cobra.Command{
	Use:   "login",
	Short: "Log in to a mnemon server with the browser",
	Args:  cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		name := authLoginName
		if name == "" {
			name = "team"
		}
		remote, err := remoteauth.Login(cmd.Context(), remoteauth.LoginRequest{
			Server:      authServer,
			Name:        name,
			DataDir:     dataDir,
			CAFile:      authCAFile,
			ServerName:  authServerName,
			MakeDefault: authLoginDefault,
		})
		if err != nil {
			return err
		}
		status := "installed"
		if authLoginDefault {
			status = "installed_default"
		}
		out := map[string]any{
			"status":    status,
			"remote":    remote.Name,
			"server":    remote.Server,
			"principal": remote.Principal,
			"default":   authLoginDefault,
			"auth":      "oauth",
		}
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(out)
	},
}

var authStatusCmd = &cobra.Command{
	Use:   "status",
	Short: "Show remote authentication status",
	RunE: func(cmd *cobra.Command, args []string) error {
		cfg, err := remoteauth.LoadAuthConfig(authConfigPath())
		if err != nil {
			return err
		}
		out := map[string]any{
			"auth_file":      authConfigPath(),
			"default_remote": cfg.DefaultRemote,
			"remotes":        cfg.Remotes,
		}
		if remote, ok := remoteauth.FindDefaultRemote(cfg); ok {
			client, err := remoteclientStatus(*remote)
			if err != nil {
				out["remote_status"] = "unreachable"
				out["error"] = err.Error()
			} else {
				out["remote_status"] = client
			}
		}
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(out)
	},
}

func remoteclientStatus(remote remoteapi.RemoteConfig) (string, error) {
	client, err := defaultRemoteClientFor(remote)
	if err != nil {
		return "", err
	}
	defer client.Close()
	if _, err := client.Status(); err != nil {
		return "", err
	}
	return "ok", nil
}

func defaultRemoteClientFor(remote remoteapi.RemoteConfig) (*remoteclient.Client, error) {
	return remoteclient.Dial(remote)
}

func init() {
	authLoginCmd.Flags().BoolVar(&authLoginDefault, "default", false, "make this remote the default storage backend")
	authLoginCmd.Flags().StringVar(&authLoginName, "name", "", "remote name (default team)")
	authLoginCmd.Flags().StringVar(&authServer, "server", "", "mnemon server base URL")
	authLoginCmd.Flags().StringVar(&authCAFile, "ca-file", "", "CA PEM for the mnemon server, when it uses a private certificate")
	authLoginCmd.Flags().StringVar(&authServerName, "server-name", "", "TLS ServerName for the mnemon server")
	authCmd.AddCommand(authLoginCmd, authStatusCmd)
	rootCmd.AddCommand(authCmd)
}
