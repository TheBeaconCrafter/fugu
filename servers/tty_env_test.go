package servers

import (
	"sort"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestProcessEnvironment(t *testing.T) {
	environ := []string{
		"PATH=/usr/bin:/bin",
		"LANG=C.UTF-8",
		"FUGU_PANEL_DATABASE_URL=postgres://fugu:secret@db/fugu",
		"PUFFER_PANEL_DATABASE_URL=postgres://fugu:secret@db/fugu",
		"PUFFER_PANEL_TOKEN_PRIVATE=secret",
		"FUGU_DEMO_PASSWORD=secret",
		"FUGUX=kept",
		"PUFFERPANEL_X=kept",
		"HOME=/root",
		"TERM=dumb",
		"broken-entry",
	}
	extra := map[string]string{
		"JAVA_OPTS":             "-Xmx1G",
		"FUGU_DEMO_CRASH_AFTER": "3", //templates may set anything
	}

	got := processEnvironment(environ, "/var/lib/fugu/servers/abc", "./start.sh", extra)
	sort.Strings(got)

	want := []string{
		"FUGUX=kept",
		"FUGU_DEMO_CRASH_AFTER=3",
		"HOME=/var/lib/fugu/servers/abc",
		"JAVA_OPTS=-Xmx1G",
		"LANG=C.UTF-8",
		"PATH=/usr/bin:/bin",
		"PUFFERPANEL_SERVER_COMMAND=./start.sh",
		"PUFFERPANEL_X=kept",
		"TERM=xterm-256color",
	}
	assert.Equal(t, want, got)
}
