package restic

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSpecNormalize(t *testing.T) {
	s, err := Spec{
		Repository:   " rclone:hetzner_box:main-repo ",
		Host:         "nc1",
		Paths:        []string{"/var/lib/fugu/servers/", "/etc/fugu", "/etc/fugu"},
		AllowedRoots: []string{"/etc/fugu/"},
		Excludes:     []string{"", "*.log"},
		Tags:         []string{"auto", "auto", " fugu "},
		Flags:        []string{"--compression max", "-x", "--exclude-caches"},
	}.Normalize()
	require.NoError(t, err)
	assert.Equal(t, "rclone:hetzner_box:main-repo", s.Repository)
	assert.Equal(t, []string{"/var/lib/fugu/servers", "/etc/fugu"}, s.Paths)
	assert.Equal(t, []string{"/etc/fugu"}, s.AllowedRoots)
	assert.Equal(t, []string{"*.log"}, s.Excludes)
	assert.Equal(t, []string{"auto", "fugu"}, s.Tags)
	assert.Equal(t, []string{"--compression=max", "--exclude-caches", "--one-file-system"}, s.Flags)
	assert.Equal(t, []string{"/etc/fugu"}, s.OutsideDefault())
}

func TestSpecNormalizeErrors(t *testing.T) {
	base := Spec{Repository: "s3:s3.amazonaws.com/bucket"}
	cases := map[string]func(s *Spec){
		"no repository":       func(s *Spec) { s.Repository = "" },
		"flag repository":     func(s *Spec) { s.Repository = "--password-command=x" },
		"unknown backend":     func(s *Spec) { s.Repository = "foo:bar" },
		"relative path":       func(s *Spec) { s.Paths = []string{"servers"} },
		"dotdot path":         func(s *Spec) { s.Paths = []string{"/var/lib/fugu/servers/../../etc"} },
		"root allowed":        func(s *Spec) { s.AllowedRoots = []string{"/"} },
		"relative root":       func(s *Spec) { s.AllowedRoots = []string{"etc"} },
		"bad host":            func(s *Spec) { s.Host = "a b" },
		"bad tag":             func(s *Spec) { s.Tags = []string{"a,b"} },
		"flag not allowed":    func(s *Spec) { s.Flags = []string{"--password-command=sh"} },
		"bad compression":     func(s *Spec) { s.Flags = []string{"--compression=ultra"} },
		"value on bool flag":  func(s *Spec) { s.Flags = []string{"--exclude-caches=yes"} },
		"newline in exclude":  func(s *Spec) { s.Excludes = []string{"a\nb"} },
		"newline in repo":     func(s *Spec) { s.Repository = "s3:x\n--y" },
		"newline in path":     func(s *Spec) { s.Paths = []string{"/a\n/b"} },
		"newline in root":     func(s *Spec) { s.AllowedRoots = []string{"/a\n/b"} },
		"empty path":          func(s *Spec) { s.Paths = []string{" "} },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			s := base
			mutate(&s)
			_, err := s.Normalize()
			assert.Error(t, err)
		})
	}
	_, err := base.Normalize()
	assert.NoError(t, err)
	_, err = Spec{Repository: "/srv/restic-repo"}.Normalize()
	assert.NoError(t, err, "a local path is a repository too")
}

func TestCheckPaths(t *testing.T) {
	s := Spec{Paths: []string{"/var/lib/fugu/servers", "/var/lib/fugu/servers/abc", "/etc/fugu/config.json"}, AllowedRoots: []string{"/etc/fugu"}}
	assert.NoError(t, s.CheckPaths("/var/lib/fugu/servers"))
	s.Paths = append(s.Paths, "/var/lib/fugu/serversX")
	assert.ErrorContains(t, s.CheckPaths("/var/lib/fugu/servers"), "outside the node's servers folder")
	s.Paths = []string{"/root"}
	assert.Error(t, s.CheckPaths("/var/lib/fugu/servers"))
}

func TestValidateEnv(t *testing.T) {
	assert.NoError(t, ValidateEnv(map[string]string{"AWS_ACCESS_KEY_ID": "x", "B2_ACCOUNT_KEY": "y"}))
	for _, k := range []string{"RESTIC_PASSWORD", "RESTIC_PASSWORD_COMMAND", "RCLONE_CONFIG", "PATH", "LD_PRELOAD", "lower", "A-B"} {
		assert.Error(t, ValidateEnv(map[string]string{k: "x"}), k)
	}
	assert.Error(t, ValidateEnv(map[string]string{"AWS_X": "a\nb"}))
}

func TestValidateRetention(t *testing.T) {
	assert.NoError(t, ValidateRetention(Retention{KeepDaily: 7}))
	assert.Error(t, ValidateRetention(Retention{KeepLast: -1}))
	assert.True(t, Retention{}.IsZero())
	assert.False(t, Retention{KeepMonthly: 1}.IsZero())
}
