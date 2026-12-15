package main

import (
	"fmt"
	"os"

	"github.com/pterm/pterm"
	"github.com/pufferpanel/pufferpanel/v3/config"
	"github.com/pufferpanel/pufferpanel/v3/database"
	"github.com/pufferpanel/pufferpanel/v3/demo/seed"
	"github.com/spf13/cobra"
)

var demoCmd = &cobra.Command{
	Use:   "demo",
	Short: "Demo/test instance helpers (never use in production)",
}

var demoSeedCmd = &cobra.Command{
	Use:   "seed",
	Short: "Fill the database with demo users, templates and servers",
	Long: "Seeds demo data (users, templates, an offline node, servers and an OAuth2 client) through the regular services.\n" +
		"Idempotent: existing records are kept. Refuses to run unless --i-know-this-is-demo is passed or " + seed.EnvVar + "=1 is set,\n" +
		"and always refuses when the database holds accounts or servers that are not demo data.",
	Args: cobra.NoArgs,
	Run:  executeDemoSeed,
}

var demoSeedConfirmed bool
var demoSeedPassword string
var demoSeedNoFiles bool

func init() {
	demoCmd.AddCommand(demoSeedCmd)

	demoSeedCmd.Flags().BoolVar(&demoSeedConfirmed, "i-know-this-is-demo", false, "confirm that this instance is a throwaway demo")
	demoSeedCmd.Flags().StringVar(&demoSeedPassword, "password", seed.DefaultPassword, "password for all demo accounts")
	demoSeedCmd.Flags().BoolVar(&demoSeedNoFiles, "no-server-files", false, "only seed the database, do not write daemon server definitions")
}

func executeDemoSeed(cmd *cobra.Command, args []string) {
	if err := seed.Allowed(demoSeedConfirmed, os.Getenv); err != nil {
		pterm.Error.Println(err.Error())
		os.Exit(1)
	}

	if !config.PanelEnabled.Value() {
		pterm.Error.Println("panel is not enabled on this instance, nothing to seed")
		os.Exit(1)
	}

	db, err := database.GetConnection()
	if err != nil {
		pterm.Error.Printfln("Failed to connect to database: %s", err.Error())
		os.Exit(1)
	}
	defer database.Close()

	if err = database.Upgrade(db, false); err != nil {
		pterm.Error.Printfln("Failed to upgrade database: %s", err.Error())
		os.Exit(1)
	}

	res, err := seed.Run(db, seed.Options{
		Password:        demoSeedPassword,
		SkipServerFiles: demoSeedNoFiles || !config.DaemonEnabled.Value(),
	})
	if err != nil {
		pterm.Error.Printfln("Seeding failed: %s", err.Error())
		os.Exit(1)
	}

	pterm.Success.Printfln("Demo data seeded (created/existing): users %d/%d, templates %d/%d, nodes %d/%d, servers %d/%d, server files %d/%d, oauth2 clients %d/%d",
		res.Users.Created, res.Users.Existing,
		res.Templates.Created, res.Templates.Existing,
		res.Nodes.Created, res.Nodes.Existing,
		res.Servers.Created, res.Servers.Existing,
		res.ServerFiles.Created, res.ServerFiles.Existing,
		res.Clients.Created, res.Clients.Existing)

	fmt.Println()
	fmt.Println("Demo accounts (password for all: " + demoSeedPassword + "):")
	for _, u := range seed.Users() {
		fmt.Printf("  %-22s %s\n", u.Email, u.Role)
	}
	fmt.Printf("OAuth2 client (client_credentials, acts as admin): %s / %s\n", seed.DemoClientID, seed.ClientSecret(demoSeedPassword))
}
