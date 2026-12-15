// Command seed fills an empty panel database with load test data: 50 users, 200 servers on the local node and
// two OAuth2 clients (loadtest-admin and loadtest-user, secret "loadtest-secret").
//
// It only uses models and services that exist in every PufferPanel v3 version, so the same file can be copied into
// an older checkout to seed an old and a new binary identically (see tools/loadtest/README.md).
//
// The accounts get fixed, public passwords. The command refuses to run without -throwaway, and refuses to touch a
// database that already has users.
package main

import (
	"flag"
	"fmt"
	"os"

	"github.com/pufferpanel/pufferpanel/v3/config"
	"github.com/pufferpanel/pufferpanel/v3/database"
	"github.com/pufferpanel/pufferpanel/v3/models"
	"github.com/pufferpanel/pufferpanel/v3/scopes"
	"github.com/pufferpanel/pufferpanel/v3/services"
)

var ownerScopes = []*scopes.Scope{
	scopes.ScopeServerView, scopes.ScopeServerViewData, scopes.ScopeServerEditData, scopes.ScopeServerEditName,
	scopes.ScopeServerClientView, scopes.ScopeServerUserView, scopes.ScopeServerTaskView, scopes.ScopeServerStart,
	scopes.ScopeServerStop, scopes.ScopeServerFileView, scopes.ScopeServerConsole, scopes.ScopeServerSendCommand,
	scopes.ScopeServerStats, scopes.ScopeServerStatus,
}

func must(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func main() {
	throwaway := flag.Bool("throwaway", false, "confirm that the configured database is a throwaway load test database")
	flag.Parse()
	if !*throwaway {
		fmt.Fprintln(os.Stderr, "refusing to seed: pass -throwaway to confirm that the configured database is a throwaway load test database")
		os.Exit(2)
	}

	must(config.LoadConfigFile(os.Getenv("PUFFER_CONFIG")))
	db, err := database.GetConnection()
	must(err)
	must(database.Upgrade(db, false))

	var existing int64
	must(db.Model(&models.User{}).Count(&existing).Error)
	if existing > 0 {
		fmt.Fprintf(os.Stderr, "refusing to seed: the database already has %d users\n", existing)
		os.Exit(2)
	}

	us := &services.User{DB: db}
	ps := &services.Permission{DB: db}
	ss := &services.Server{DB: db}
	os2 := &services.OAuth2{DB: db}

	users := make([]*models.User, 0, 50)
	for i := 0; i < 50; i++ {
		u := &models.User{Username: fmt.Sprintf("user%02d", i), Email: fmt.Sprintf("user%02d@example.com", i)}
		if i == 0 {
			u.Username, u.Email = "admin", "admin@example.com"
		}
		must(u.SetPassword("loadtest"))
		must(us.Create(u))
		users = append(users, u)
		p, err := ps.GetForUserAndServer(u.ID, "")
		must(err)
		p.Scopes = []*scopes.Scope{scopes.ScopeLogin, scopes.ScopeSelfEdit, scopes.ScopeSelfClients}
		if i == 0 {
			p.Scopes = append(p.Scopes, scopes.ScopeAdmin)
		}
		must(ps.UpdatePermissions(p))
	}

	for i := 0; i < 200; i++ {
		s := &models.Server{
			Identifier: fmt.Sprintf("%08X", 0x10000000+i),
			Name:       fmt.Sprintf("Server %03d", i),
			NodeID:     0,
			IP:         "0.0.0.0",
			Port:       uint16(20000 + i),
			Type:       "minecraft-java",
		}
		must(ss.Create(s))
		//user01 is a heavy regular user with 40 servers, everybody else owns 4
		owners := []*models.User{users[1+i%49]}
		if i < 40 && i%49 != 0 {
			owners = append(owners, users[1])
		}
		for _, u := range owners {
			p, err := ps.GetForUserAndServer(u.ID, s.Identifier)
			must(err)
			if p.ID != 0 {
				continue
			}
			p.Scopes = ownerScopes
			must(ps.UpdatePermissions(p))
		}
	}

	for _, c := range []struct {
		id   string
		user *models.User
	}{{"loadtest-admin", users[0]}, {"loadtest-user", users[1]}} {
		client := &models.Client{ClientId: c.id, UserId: c.user.ID, Name: c.id}
		must(client.SetClientSecret("loadtest-secret"))
		must(os2.Create(client))
	}
	fmt.Println("seeded 50 users, 200 servers, 2 oauth2 clients")
}
