package utils

import (
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestReplaceTokens(t *testing.T) {
	mapping := createSourceMap()

	resultTest := ReplaceTokens("TEST ${val1}", mapping, PlainReplace)
	assert.Equal(t, "TEST RESULT1", resultTest)

	resultTest = ReplaceTokens("TEST val1", mapping, PlainReplace)
	assert.Equal(t, "TEST val1", resultTest)

	resultTest = ReplaceTokens("TEST val1", mapping, PlainReplace)
	assert.Equal(t, "TEST val1", resultTest)
}

func TestReplaceTokensInMaps(t *testing.T) {
	mapping := createSourceMap()
	data := []string{
		"TEST ${val1}",
		"TEST2",
		"TEST ${1234567}",
		"${int}",
	}
	expected := []string{
		"TEST RESULT1",
		"TEST2",
		"TEST RESULT3",
		"436",
	}

	resultTest := ReplaceTokensInArr(data, mapping)
	assert.Equal(t, expected, resultTest)
}

func createSourceMap() map[string]interface{} {
	source := make(map[string]interface{})

	source["val1"] = "RESULT1"
	source["value2"] = "RESULT2"
	source["1234567"] = "RESULT3"
	source["val123"] = "RESULT4"
	source["int"] = 436

	return source
}

func TestSplitArguments(t *testing.T) {
	tests := []struct {
		name          string
		args          string
		wantCmd       string
		wantArguments []string
	}{
		{
			args:          "java -jar test.jar",
			wantCmd:       "java",
			wantArguments: []string{"-jar", "test.jar"},
		},
		{
			args:          "java -jar \"test.jar\"",
			wantCmd:       "java",
			wantArguments: []string{"-jar", "test.jar"},
		},
		{
			args:          "java -jar \"test this.jar\"",
			wantCmd:       "java",
			wantArguments: []string{"-jar", "test this.jar"},
		},
		{
			args:          "java -jar \"test this.jar\" noGui",
			wantCmd:       "java",
			wantArguments: []string{"-jar", "test this.jar", "noGui"},
		},
		{
			args:          "\"C:\\\\Program Files\\\\Java\\\\bin\\\\java.exe\" -jar \"test this.jar\" noGui",
			wantCmd:       "C:\\Program Files\\Java\\bin\\java.exe",
			wantArguments: []string{"-jar", "test this.jar", "noGui"},
		},
		{
			args:          "java",
			wantCmd:       "java",
			wantArguments: []string{},
		},
		{
			args:          "java -jar  server.jar",
			wantCmd:       "java",
			wantArguments: []string{"-jar", "server.jar"},
		},
		{
			args:          "java -jar      server.jar    ",
			wantCmd:       "java",
			wantArguments: []string{"-jar", "server.jar"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gotCmd, gotArguments := SplitArguments(tt.args)
			if gotCmd != tt.wantCmd {
				t.Errorf("SplitArguments() gotCmd = %v, want %v", gotCmd, tt.wantCmd)
			}
			if !reflect.DeepEqual(gotArguments, tt.wantArguments) {
				t.Errorf("SplitArguments() gotArguments = %v, want %v", gotArguments, tt.wantArguments)
			}
		})
	}
}

func TestMergeArguments(t *testing.T) {
	tests := []struct {
		args     []string
		expected string
	}{
		{
			expected: "java -jar test.jar",
			args:     []string{"java", "-jar", "test.jar"},
		},
		{
			expected: "java -jar \"test.jar\"",
			args:     []string{"java", "-jar", "\"test.jar\""},
		},
		{
			expected: "java -jar \"test this.jar\"",
			args:     []string{"java", "-jar", "test this.jar"},
		},
		{
			expected: "java -jar \"test this.jar\" noGui",
			args:     []string{"java", "-jar", "test this.jar", "noGui"},
		},
		{
			expected: "\"C:\\\\Program Files\\\\Java\\\\bin\\\\java.exe\" -jar \"test this.jar\" noGui",
			args:     []string{"\"C:\\\\Program Files\\\\Java\\\\bin\\\\java.exe\"", "-jar", "test this.jar", "noGui"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.expected, func(t *testing.T) {
			result := MergeArguments(tt.args)
			if result != tt.expected {
				t.Errorf("MergeArguments() got = %v, want %v", result, tt.expected)
			}
		})
	}
}

func TestShellReplace(t *testing.T) {
	tests := []struct {
		name     string
		str      string
		data     map[string]any
		expected string
	}{
		{
			str:      "",
			data:     map[string]any{},
			expected: "",
		},
		{
			str:      "test",
			data:     map[string]any{},
			expected: "test",
		},
		{
			str:      "testing \" test",
			data:     map[string]any{},
			expected: "testing \" test",
		},
		{
			str: "testing \" test",
			data: map[string]any{
				"test": "FAKE",
			},
			expected: "testing \" test",
		},
		{
			str: "testing ${test}",
			data: map[string]any{
				"test": "FAKE",
			},
			expected: "testing FAKE",
		},
		{
			str: "${test}ing ${test}",
			data: map[string]any{
				"test": "FAKE",
			},
			expected: "FAKEing FAKE",
		},
		{
			str: "testing ${test}",
			data: map[string]any{
				"test": " > FAKE",
			},
			expected: "testing  > FAKE",
		},
		{
			name: "unbalanced quote",
			str:  "testing ${test}",
			data: map[string]any{
				"test": "FAKE \\\"test data\"",
			},
			expected: "testing FAKE \\\"test data\"",
		},
	}
	for _, tt := range tests {
		name := tt.name
		if name == "" {
			name = tt.str
		}
		t.Run(name, func(t *testing.T) {
			result := ReplaceTokens(tt.str, tt.data, ShellReplace)
			if result != tt.expected {
				t.Errorf("ReplaceTokens() got = %v, want %v", result, tt.expected)
			}
		})
	}
}

// TestShellReplaceArgv starts the replaced command the way Fugu does and checks the arguments the
// program receives: host servers through bash -c '${PUFFERPANEL_SERVER_COMMAND}' (servers/tty.go),
// docker servers through SplitArguments (servers/docker.go). Shell syntax in a value must never run.
func TestShellReplaceArgv(t *testing.T) {
	dir := t.TempDir()
	marker := filepath.Join(dir, "executed")
	tests := []struct {
		name   string
		value  string
		host   []string // arguments on a host server
		docker []string // arguments in a docker container (nil: same as host)
	}{
		{"empty value adds no argument", "", []string{"-Xmx512M", "-jar", "server.jar"}, nil},
		{"several flags stay separate arguments", "-Xms1G  -XX:+UseG1GC", []string{"-Xmx512M", "-Xms1G", "-XX:+UseG1GC", "-jar", "server.jar"}, nil},
		{"single value", "nogui", []string{"-Xmx512M", "nogui", "-jar", "server.jar"}, nil},
		{"quotes group words only in docker", `-Dmotd="Hello world"`,
			[]string{"-Xmx512M", `-Dmotd="Hello`, `world"`, "-jar", "server.jar"},
			[]string{"-Xmx512M", "-Dmotd=Hello world", "-jar", "server.jar"}},
		{"shell syntax is passed on literally", "x; touch " + marker + " $(touch " + marker + ") | tee " + marker,
			[]string{"-Xmx512M", "x;", "touch", marker, "$(touch", marker + ")", "|", "tee", marker, "-jar", "server.jar"},
			[]string{"-Xmx512M", "x;", "touch", marker, "$(touch", marker + ")", "|", "tee", marker, "-jar", "server.jar"}},
		{"backticks are passed on literally", "`touch " + marker + "`",
			[]string{"-Xmx512M", "`touch", marker + "`", "-jar", "server.jar"},
			[]string{"-Xmx512M", "`touch", marker + "`", "-jar", "server.jar"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			line := ReplaceTokens("printf %s\\n -Xmx512M ${flags} -jar server.jar", map[string]any{"flags": tt.value}, ShellReplace)

			// host server: the same invocation as servers/tty.go (createCmd with unshare disabled)
			cmd := exec.Command("bash", "-c", "${PUFFERPANEL_SERVER_COMMAND}")
			cmd.Dir = dir
			cmd.Env = append(os.Environ(), "PUFFERPANEL_SERVER_COMMAND="+line)
			out, err := cmd.Output()
			if err != nil {
				t.Fatalf("bash -c %q: %v", line, err)
			}
			got := strings.Split(strings.TrimSuffix(string(out), "\n"), "\n")
			if !slices.Equal(got, tt.host) {
				t.Errorf("host: command %q\ngot  %q\nwant %q", line, got, tt.host)
			}
			if _, err := os.Stat(marker); err == nil {
				t.Fatalf("a shell command in the value was executed: %q", line)
			}

			// docker server: servers/docker.go splits the command itself
			want := tt.docker
			if want == nil {
				want = tt.host
			}
			program, args := SplitArguments(line)
			if program != "printf" || !slices.Equal(args[1:], want) {
				t.Errorf("docker: command %q\ngot  %q %q\nwant printf %q", line, program, args, want)
			}
		})
	}
}
