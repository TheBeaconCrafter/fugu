package networktest

import (
	"archive/zip"
	"bytes"
	"sort"
)

// Jar builds a jar (zip) in memory from file names and contents, in name order.
func Jar(files map[string]string) []byte {
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	names := make([]string, 0, len(files))
	for n := range files {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		f, err := w.Create(n)
		if err != nil {
			panic(err)
		}
		if _, err = f.Write([]byte(files[n])); err != nil {
			panic(err)
		}
	}
	if err := w.Close(); err != nil {
		panic(err)
	}
	return buf.Bytes()
}

// Manifest returns a META-INF/MANIFEST.MF with the given main attributes (in order: key, value, ...).
func Manifest(kv ...string) string {
	s := "Manifest-Version: 1.0\r\n"
	for i := 0; i+1 < len(kv); i += 2 {
		s += kv[i] + ": " + kv[i+1] + "\r\n"
	}
	return s + "\r\n"
}

// PaperJar is a paperclip jar of a Paper-like software ("paper", "purpur", "folia", "asp-server") and version.
func PaperJar(software, mcVersion string) []byte {
	return Jar(map[string]string{
		"META-INF/MANIFEST.MF":   Manifest("Main-Class", "io.papermc.paperclip.Main"),
		"META-INF/versions.list": "abc\t" + software + "-" + mcVersion + "\t" + software + "-" + mcVersion + ".jar\n",
		"version.json":           `{"id":"` + mcVersion + `","name":"` + mcVersion + `"}`,
	})
}

// VelocityJar is a Velocity proxy jar ("3.4.0-SNAPSHOT", build "500").
func VelocityJar(version, build string) []byte {
	return Jar(map[string]string{
		"META-INF/MANIFEST.MF": Manifest("Main-Class", "com.velocitypowered.proxy.Velocity", "Implementation-Title", "Velocity",
			"Implementation-Version", version+" (git-abcdef-b"+build+")"),
	})
}

// BukkitPlugin is a plugin jar with a plugin.yml.
func BukkitPlugin(name, version string) []byte {
	return Jar(map[string]string{"plugin.yml": "name: " + name + "\nversion: '" + version + "'\nmain: a.b.C\nauthors: [someone]\n"})
}

// VelocityPlugin is a plugin jar with a velocity-plugin.json.
func VelocityPlugin(id, name, version string) []byte {
	return Jar(map[string]string{"velocity-plugin.json": `{"id":"` + id + `","name":"` + name + `","version":"` + version + `","authors":["x"]}`})
}

// FabricMod is a mod jar with a fabric.mod.json.
func FabricMod(id, version string) []byte {
	return Jar(map[string]string{"fabric.mod.json": `{"schemaVersion":1,"id":"` + id + `","version":"` + version + `","name":"` + id + `","authors":["a",{"name":"b"}]}`})
}
