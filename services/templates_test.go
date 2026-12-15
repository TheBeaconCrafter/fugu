package services

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// sampleTemplate is shaped like a typical template of the community repo.
const sampleTemplate = `{
  "type": "minecraft-java",
  "display": "%s",
  "requirements": {"arch": "amd64", "binaries": ["java"]},
  "install": [
    {"type": "mojangdl", "version": "${version}", "target": "server.jar"},
    {"type": "writefile", "target": "eula.txt", "text": "eula=${eula}"},
    {"type": "command", "commands": ["echo installed"]}
  ],
  "run": {
    "command": "java -Xmx${memory}M -jar server.jar",
    "stop": "stop",
    "pre": [],
    "post": [],
    "environmentVars": {"JAVA_HOME": "/usr/lib/jvm"}
  },
  "data": {
    "version": {"value": "latest", "required": true, "desc": "Version of Minecraft to install", "display": "Version", "internal": false, "type": "string"},
    "memory": {"value": "1024", "required": true, "desc": "How much memory in MB to allocate", "display": "Memory (MB)", "internal": false, "type": "integer"},
    "eula": {"value": false, "required": true, "desc": "Do you agree to the EULA", "display": "EULA", "internal": false, "type": "boolean"},
    "motd": {"value": "A server", "required": false, "desc": "Message of the day", "display": "MOTD", "internal": false, "type": "string"}
  },
  "environment": {"type": "host"},
  "supportedEnvironments": [{"type": "host"}, {"type": "docker", "image": "pufferpanel/minecraft"}]
}`

func writeRepo(tb testing.TB, dir string, count int) {
	tb.Helper()
	for i := 0; i < count; i++ {
		folder := filepath.Join(dir, fmt.Sprintf("game%03d", i))
		require.NoError(tb, os.MkdirAll(folder, 0755))
		require.NoError(tb, os.WriteFile(filepath.Join(folder, fmt.Sprintf("template%03d.json", i)), []byte(fmt.Sprintf(sampleTemplate, fmt.Sprintf("Template %d", i))), 0644))
		require.NoError(tb, os.WriteFile(filepath.Join(folder, "data.json"), []byte(`{"not": "a template"}`), 0644))
		require.NoError(tb, os.WriteFile(filepath.Join(folder, "README.md"), []byte("# readme"), 0644))
	}
	require.NoError(tb, os.MkdirAll(filepath.Join(dir, ".git"), 0755))
}

func setRepoRefreshed(repoId uint, path string, refreshed time.Time) {
	pathLock.Lock()
	defer pathLock.Unlock()
	existingPaths[repoId] = repoCache{Path: path, LastRefreshed: refreshed}
}

func cleanupRepo(tb testing.TB, repoId uint) {
	tb.Cleanup(func() {
		pathLock.Lock()
		delete(existingPaths, repoId)
		pathLock.Unlock()
		repoSummariesLock.Lock()
		delete(repoSummaries, repoId)
		repoSummariesLock.Unlock()
	})
}

func TestReadTemplateSummaries(t *testing.T) {
	dir := t.TempDir()
	writeRepo(t, dir, 3)
	//broken templates are skipped, not fatal
	require.NoError(t, os.WriteFile(filepath.Join(dir, "game000", "broken.json"), []byte("{"), 0644))
	//files at the root are ignored
	require.NoError(t, os.WriteFile(filepath.Join(dir, "root.json"), []byte("{}"), 0644))

	templates, err := readTemplateSummaries(dir)
	require.NoError(t, err)
	require.Len(t, templates, 3)
	for i, v := range templates {
		assert.Equal(t, fmt.Sprintf("template%03d", i), v.Name)
		assert.Equal(t, fmt.Sprintf("Template %d", i), v.Server.Display)
		assert.Equal(t, "minecraft-java", v.Server.Type.Type)
		assert.Equal(t, "host", v.Server.Environment.Type)
		assert.Len(t, v.Server.SupportedEnvironments, 2)
		assert.Equal(t, []string{"java"}, v.Server.Requirements.Binaries)
		//listing only returns the summary fields
		assert.Nil(t, v.Server.Variables)
		assert.Nil(t, v.Server.Installation)
	}

	_, err = readTemplateSummaries(filepath.Join(dir, "missing"))
	assert.Error(t, err)
}

func TestGetRepoTemplateSummaries_Cache(t *testing.T) {
	const repoId = 9001
	cleanupRepo(t, repoId)
	dir := t.TempDir()
	writeRepo(t, dir, 2)

	refreshed := time.Now()
	setRepoRefreshed(repoId, dir, refreshed)

	first, err := getRepoTemplateSummaries(repoId, dir)
	require.NoError(t, err)
	require.Len(t, first, 2)

	//callers may modify the result without corrupting the cache
	first[0].Name = "changed"
	first = append(first[:1], first[2:]...)

	//a new template on disk is not seen until the repo is refreshed
	writeRepo(t, dir, 3)
	second, err := getRepoTemplateSummaries(repoId, dir)
	require.NoError(t, err)
	require.Len(t, second, 2)
	assert.Equal(t, "template000", second[0].Name)

	setRepoRefreshed(repoId, dir, refreshed.Add(time.Minute))
	third, err := getRepoTemplateSummaries(repoId, dir)
	require.NoError(t, err)
	assert.Len(t, third, 3)

	//a different checkout path is never served from the cache of the old one
	otherDir := t.TempDir()
	writeRepo(t, otherDir, 1)
	setRepoRefreshed(repoId, otherDir, refreshed.Add(time.Minute))
	fourth, err := getRepoTemplateSummaries(repoId, otherDir)
	require.NoError(t, err)
	assert.Len(t, fourth, 1)
}

func TestGetRepoTemplateSummaries_Empty(t *testing.T) {
	const repoId = 9002
	cleanupRepo(t, repoId)
	dir := t.TempDir()
	setRepoRefreshed(repoId, dir, time.Now())

	templates, err := getRepoTemplateSummaries(repoId, dir)
	require.NoError(t, err)
	assert.Nil(t, templates, "an empty repo must still serialize as null")
}

func TestGetRepoTemplateSummaries_Error(t *testing.T) {
	const repoId = 9003
	cleanupRepo(t, repoId)
	dir := filepath.Join(t.TempDir(), "missing")
	setRepoRefreshed(repoId, dir, time.Now())

	_, err := getRepoTemplateSummaries(repoId, dir)
	assert.Error(t, err)

	//errors are not cached
	writeRepo(t, dir, 1)
	templates, err := getRepoTemplateSummaries(repoId, dir)
	require.NoError(t, err)
	assert.Len(t, templates, 1)
}

// BenchmarkRepoTemplateList is listing the templates of a repo with 150 templates (the "create server" page).
func BenchmarkRepoTemplateList(b *testing.B) {
	dir := b.TempDir()
	writeRepo(b, dir, 150)

	b.Run("uncached", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			if _, err := readTemplateSummaries(dir); err != nil {
				b.Fatal(err)
			}
		}
	})

	b.Run("cached", func(b *testing.B) {
		const repoId = 9004
		cleanupRepo(b, repoId)
		setRepoRefreshed(repoId, dir, time.Now())
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			if _, err := getRepoTemplateSummaries(repoId, dir); err != nil {
				b.Fatal(err)
			}
		}
	})
}
