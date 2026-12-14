package main

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/spf13/cobra"
	"github.com/suxatcode/mnemon/internal/embed"
	"github.com/suxatcode/mnemon/internal/model"
	"github.com/suxatcode/mnemon/internal/remoteauth"
	"github.com/suxatcode/mnemon/internal/remoteserver"
	"github.com/suxatcode/mnemon/internal/store"
)

var (
	addr         string
	dataDir      string
	storeName    string
	tlsCert      string
	tlsKey       string
	embedModel   string
	databaseURL  string
	maxInsights  int
	serveUI      bool
	registration bool

	issuePrincipal string
	issueRole      string

	oidcIssuer         string
	oidcClientID       string
	oidcClientSecret   string
	oidcPrincipalClaim string
	oidcAllowClaim     string
	oidcAllowValue     string
	oidcProvision      string
)

func main() {
	root := &cobra.Command{
		Use:   "mnemon-server",
		Short: "Remote Mnemon memory gateway",
	}
	root.AddCommand(serveCmd(), userCmd())
	if err := root.Execute(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func defaultServerDataDir() string {
	if env := os.Getenv("MNEMON_DATA_DIR"); env != "" {
		return env
	}
	return filepath.Join(store.DefaultDataDir(), "server")
}

func serveCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "serve",
		Short: "Serve the remote Mnemon HTTPS API",
		RunE: func(cmd *cobra.Command, args []string) error {
			var external *remoteauth.ExternalOIDC
			if oidcIssuer != "" {
				external = &remoteauth.ExternalOIDC{
					Issuer:         oidcIssuer,
					ClientID:       oidcClientID,
					ClientSecret:   oidcClientSecret,
					PrincipalClaim: oidcPrincipalClaim,
					AllowClaim:     oidcAllowClaim,
					AllowValue:     oidcAllowValue,
					Provision:      oidcProvision,
				}
			}
			return remoteserver.Serve(remoteserver.ServeOptions{
				Addr:         addr,
				TLSCert:      tlsCert,
				TLSKey:       tlsKey,
				DataDir:      dataDir,
				StoreName:    storeName,
				DatabaseURL:  databaseURL,
				EmbedModel:   embedModel,
				MaxInsights:  maxInsights,
				UI:           serveUI,
				Registration: registration,
				External:     external,
			})
		},
	}
	cmd.Flags().StringVar(&addr, "addr", ":7443", "listen address")
	cmd.Flags().StringVar(&dataDir, "data-dir", defaultServerDataDir(), "server data directory (SQLite)")
	cmd.Flags().StringVar(&storeName, "store", store.DefaultStoreName, "server store name (SQLite)")
	cmd.Flags().StringVar(&databaseURL, "database-url", os.Getenv("MNEMON_DATABASE_URL"), "postgres URL; if set, SQLite is not used")
	cmd.Flags().StringVar(&tlsCert, "tls-cert", "", "TLS certificate PEM (required for TLS)")
	cmd.Flags().StringVar(&tlsKey, "tls-key", "", "TLS private key PEM")
	cmd.Flags().BoolVar(&registration, "registration", true, "allow email and password registration")
	cmd.Flags().StringVar(&oidcIssuer, "oidc-issuer", "", "optional external issuer; tokens are checked by introspection")
	cmd.Flags().StringVar(&oidcClientID, "oidc-client-id", "", "external issuer client id")
	cmd.Flags().StringVar(&oidcClientSecret, "oidc-client-secret", "", "external issuer client secret, when introspection requires one")
	cmd.Flags().StringVar(&oidcPrincipalClaim, "oidc-principal-claim", "preferred_username", "introspection claim used as the principal")
	cmd.Flags().StringVar(&oidcAllowClaim, "oidc-allow-claim", "", "claim that must contain --oidc-allow-value")
	cmd.Flags().StringVar(&oidcAllowValue, "oidc-allow-value", "", "required value of --oidc-allow-claim")
	cmd.Flags().StringVar(&oidcProvision, "oidc-provision", remoteauth.ProvisionAuto, "auto (first valid token creates a user) or allowlist")
	cmd.Flags().IntVar(&maxInsights, "max-insights", store.MaxInsightsFromEnv(store.ServerDefaultMaxInsights), "per-principal personal insight cap (env: MNEMON_MAX_INSIGHTS)")
	cmd.Flags().StringVar(&embedModel, "embed-model", "", fmt.Sprintf("Ollama embedding model (default: %s)", embed.DefaultModel))
	cmd.Flags().BoolVar(&serveUI, "ui", false, "serve the embedded graph viewer under /ui/")
	return cmd
}

func openDB() (*store.DB, error) {
	return store.OpenWithOptions(store.Options{
		DataDir:     store.StoreDir(dataDir, storeName),
		DatabaseURL: databaseURL,
	})
}

func userCmd() *cobra.Command {
	root := &cobra.Command{
		Use:   "user",
		Short: "Manage principals",
	}
	revoke := &cobra.Command{
		Use:   "revoke",
		Short: "Revoke all tokens for a principal and disable the account",
		RunE: func(cmd *cobra.Command, args []string) error {
			if issuePrincipal == "" {
				return fmt.Errorf("--principal is required")
			}
			db, err := openDB()
			if err != nil {
				return err
			}
			defer db.Close()
			if err := db.RevokePrincipalTokens(issuePrincipal); err != nil {
				return err
			}
			if err := db.SetPrincipalDisabled(issuePrincipal, true); err != nil {
				return err
			}
			fmt.Printf("revoked principal %s\n", issuePrincipal)
			return nil
		},
	}
	revoke.Flags().StringVar(&dataDir, "data-dir", defaultServerDataDir(), "server data directory (SQLite)")
	revoke.Flags().StringVar(&storeName, "store", store.DefaultStoreName, "server store name")
	revoke.Flags().StringVar(&databaseURL, "database-url", os.Getenv("MNEMON_DATABASE_URL"), "postgres URL")
	revoke.Flags().StringVar(&issuePrincipal, "principal", "", "principal to revoke")

	add := &cobra.Command{
		Use:   "add",
		Short: "Create a principal without a password (for an external issuer allowlist)",
		RunE: func(cmd *cobra.Command, args []string) error {
			if issuePrincipal == "" {
				return fmt.Errorf("--principal is required")
			}
			if issueRole == "" {
				issueRole = model.RoleUser
			}
			if issueRole != model.RoleUser && issueRole != model.RoleOrg {
				return fmt.Errorf("role must be user or org")
			}
			db, err := openDB()
			if err != nil {
				return err
			}
			defer db.Close()
			if err := db.UpsertPrincipal(issuePrincipal, issueRole); err != nil {
				return err
			}
			fmt.Printf("added principal %s role %s\n", issuePrincipal, issueRole)
			return nil
		},
	}
	add.Flags().StringVar(&dataDir, "data-dir", defaultServerDataDir(), "server data directory (SQLite)")
	add.Flags().StringVar(&storeName, "store", store.DefaultStoreName, "server store name")
	add.Flags().StringVar(&databaseURL, "database-url", os.Getenv("MNEMON_DATABASE_URL"), "postgres URL")
	add.Flags().StringVar(&issuePrincipal, "principal", "", "principal to add")
	add.Flags().StringVar(&issueRole, "role", model.RoleUser, "role: user or org")
	root.AddCommand(revoke, add)
	return root
}
