// Command driver runs the network end-to-end test against a Fugu panel (test/e2e/network/run.sh): it creates a
// real Velocity proxy, spins up a real Paper server through the network API, checks that the proxy knows and
// reaches it, runs a bulk power action and tears the server down again.
package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/dreamscached/minequery/v2"
)

var (
	base     = flag.String("url", "http://127.0.0.1:8080", "panel URL")
	email    = flag.String("email", "admin@e2e.local", "admin email")
	password = flag.String("password", "e2e-password-1", "admin password")
	velocity = flag.String("velocity", "4.4.1", "Velocity version (fill.papermc.io)")
	paper    = flag.String("paper", "1.21.4", "Paper version (fill.papermc.io)")
	blvJar   = flag.String("blv-jar", "", "BeaconLabsVelocity jar: use runtime registration instead of a proxy restart")

	client  *http.Client
	started = time.Now()
)

const (
	proxyID    = "proxye2e"
	proxyPort  = 25577
	backend    = "e2ebackend"
	backendMOT = "fugu-e2e-backend"
	secret     = "fugu-e2e-forwarding-secret"
)

func main() {
	flag.Parse()
	jar, _ := cookiejar.New(nil)
	client = &http.Client{Jar: jar, Timeout: 10 * time.Minute}
	if err := run(); err != nil {
		say("FAIL: %s", err)
		os.Exit(1)
	}
	say("E2E OK in %s", time.Since(started).Round(time.Second))
}

func say(format string, args ...any) {
	fmt.Printf("[%6.1fs] %s\n", time.Since(started).Seconds(), fmt.Sprintf(format, args...))
}

func call(method, path string, body any, out any) (int, error) {
	var r io.Reader
	ct := ""
	switch b := body.(type) {
	case nil:
	case []byte:
		r, ct = bytes.NewReader(b), "application/octet-stream"
	case string:
		r, ct = strings.NewReader(b), "text/plain"
	default:
		data, err := json.Marshal(b)
		if err != nil {
			return 0, err
		}
		r, ct = bytes.NewReader(data), "application/json"
	}
	req, err := http.NewRequest(method, *base+path, r)
	if err != nil {
		return 0, err
	}
	if ct != "" {
		req.Header.Set("Content-Type", ct)
	}
	res, err := client.Do(req)
	if err != nil {
		return 0, err
	}
	defer res.Body.Close()
	data, _ := io.ReadAll(res.Body)
	if res.StatusCode >= 300 {
		return res.StatusCode, fmt.Errorf("%s %s: HTTP %d: %s", method, path, res.StatusCode, strings.TrimSpace(string(data)))
	}
	if out != nil {
		if s, ok := out.(*string); ok {
			*s = string(data)
			return res.StatusCode, nil
		}
		if err := json.Unmarshal(data, out); err != nil {
			return res.StatusCode, fmt.Errorf("%s %s: %w: %s", method, path, err, data)
		}
	}
	return res.StatusCode, nil
}

func must(err error) {
	if err != nil {
		panic(err)
	}
}

func run() (err error) {
	defer func() {
		if p := recover(); p != nil {
			err = fmt.Errorf("%v", p)
		}
	}()

	say("logging in")
	deadline := time.Now().Add(90 * time.Second)
	for {
		_, err := call("POST", "/auth/login", map[string]string{"email": *email, "password": *password}, nil)
		if err == nil {
			break
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("login: %w", err)
		}
		time.Sleep(time.Second)
	}

	runtime := *blvJar != ""
	createProxy(runtime)

	say("network overview")
	var overview struct {
		Proxies []struct {
			ServerID   string `json:"serverId"`
			Software   string `json:"software"`
			BeaconLabs *struct {
				Version         string `json:"version"`
				RuntimeRegister bool   `json:"runtimeRegister"`
			} `json:"beaconlabs"`
		} `json:"proxies"`
	}
	deadline = time.Now().Add(30 * time.Second)
	for {
		_, err := call("GET", "/api/network", nil, &overview)
		must(err)
		if len(overview.Proxies) == 1 && (!runtime || (overview.Proxies[0].BeaconLabs != nil && overview.Proxies[0].BeaconLabs.RuntimeRegister)) {
			break
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("the proxy is not detected as wanted: %+v", overview)
		}
		_, _ = call("POST", "/api/network/members/refresh", map[string]any{}, nil)
		time.Sleep(2 * time.Second)
	}
	say("proxy detected: %s (BeaconLabsVelocity runtime register: %t)", overview.Proxies[0].Software, runtime)

	var ports struct {
		Ports []int `json:"ports"`
	}
	_, err = call("GET", "/api/network/ports?count=3", nil, &ports)
	must(err)
	say("free ports: %v", ports.Ports)

	spin := map[string]any{
		"name": backend, "display": "Fugu e2e backend",
		"spec": map[string]any{"software": map[string]any{"type": "paper", "version": *paper}, "java": 21, "memory": 1024, "motd": backendMOT},
		"try":  true, "temporary": map[string]any{"minutes": 60},
	}
	if !runtime {
		spin["restartProxies"] = "restart"
	}
	var plan struct {
		Hash     string   `json:"hash"`
		Warnings []string `json:"warnings"`
		Steps    []struct {
			Name     string   `json:"name"`
			Commands []string `json:"commands"`
			Notes    []string `json:"notes"`
		} `json:"steps"`
	}
	_, err = call("POST", "/api/network/plan", map[string]any{"action": "spinup", "request": spin}, &plan)
	must(err)
	for _, s := range plan.Steps {
		say("  plan: %s %v", s.Name, s.Commands)
	}
	spin["planHash"] = plan.Hash
	var job jobView
	_, err = call("POST", "/api/network/servers", spin, &job)
	must(err)
	say("spin-up job %d started", job.ID)
	job = waitJob(job.ID, 8*time.Minute)
	if job.Status != "success" {
		return fmt.Errorf("spin-up job ended %s", job.Status)
	}

	serverID := findMember(backend)
	if serverID == "" {
		return errors.New("the new server is not a network member")
	}
	var def struct {
		Data map[string]struct {
			Value any `json:"value"`
		} `json:"data"`
	}
	_, err = call("GET", "/api/servers/"+serverID+"/definition", nil, &def)
	must(err)
	port := int(def.Data["port"].Value.(float64))
	say("backend %s on port %d", serverID, port)

	var paperGlobal string
	_, err = call("GET", "/api/servers/"+serverID+"/file/config/paper-global.yml", nil, &paperGlobal)
	must(err)
	if !strings.Contains(paperGlobal, secret) || !strings.Contains(paperGlobal, "velocity:") {
		return fmt.Errorf("paper-global.yml has no velocity forwarding:\n%s", paperGlobal)
	}
	say("paper-global.yml: modern forwarding with the proxy's secret (Paper kept it after its first start: %t)", strings.Contains(paperGlobal, "_version"))
	var props string
	_, err = call("GET", "/api/servers/"+serverID+"/file/server.properties", nil, &props)
	must(err)
	if !strings.Contains(props, "online-mode=false") {
		return fmt.Errorf("server.properties is not offline mode:\n%s", props)
	}

	var toml string
	_, err = call("GET", "/api/servers/"+proxyID+"/file/velocity.toml", nil, &toml)
	must(err)
	entry := fmt.Sprintf("%s = \"127.0.0.1:%d\"", backend, port)
	if !strings.Contains(toml, entry) {
		return fmt.Errorf("velocity.toml has no %s:\n%s", entry, toml)
	}
	say("velocity.toml: %s", entry)

	motd, err := ping(port, 10*time.Second)
	if err != nil || !strings.Contains(motd, backendMOT) {
		return fmt.Errorf("backend ping: %q %v", motd, err)
	}
	say("backend answers the status ping: %q", motd)

	if runtime {
		out := consoleCommand(proxyID, "labsvelocity servers list", "BeaconLabs servers: "+backend)
		say("proxy lists it at runtime: %s", out)
	} else {
		// restarted proxy: ping passthrough of the try list shows the backend's MOTD through the proxy
		motd, err := pingUntil(proxyPort, backendMOT, 90*time.Second)
		if err != nil {
			return fmt.Errorf("proxy ping passthrough: %q %v", motd, err)
		}
		say("the proxy reaches it (ping passthrough through :%d): %q", proxyPort, motd)
	}

	say("bulk power: restart the backend and wait until it answers")
	_, err = call("POST", "/api/network/jobs", map[string]any{"action": "power", "request": map[string]any{
		"servers": []string{backend}, "action": "restart", "wait": true}}, &job)
	must(err)
	if job = waitJob(job.ID, 4*time.Minute); job.Status != "success" {
		return fmt.Errorf("power job ended %s", job.Status)
	}

	say("teardown")
	_, err = call("POST", "/api/network/jobs", map[string]any{"action": "teardown", "request": map[string]any{"servers": []string{backend}}}, &job)
	must(err)
	if job = waitJob(job.ID, 4*time.Minute); job.Status != "success" {
		return fmt.Errorf("teardown job ended %s", job.Status)
	}
	_, err = call("GET", "/api/servers/"+proxyID+"/file/velocity.toml", nil, &toml)
	must(err)
	if strings.Contains(toml, backend) {
		return fmt.Errorf("velocity.toml still has %s:\n%s", backend, toml)
	}
	if code, _ := call("GET", "/api/servers/"+serverID, nil, nil); code != http.StatusNotFound {
		return fmt.Errorf("the server still exists (HTTP %d)", code)
	}
	if findMember(backend) != "" {
		return errors.New("the member is still listed")
	}
	if runtime {
		out := consoleCommand(proxyID, "labsvelocity servers list", "")
		if strings.Contains(out, "BeaconLabs servers: "+backend) {
			return fmt.Errorf("the proxy still lists it: %s", out)
		}
	}
	say("cleaned up: velocity.toml entry, server and member are gone")
	return nil
}

func createProxy(runtime bool) {
	say("creating the Velocity %s proxy", *velocity)
	def := map[string]any{
		"type": "minecraft-java", "name": "proxy-e2e", "node": 0, "users": []string{"admin"}, "display": "Velocity",
		"data": map[string]any{
			"port":    map[string]any{"type": "integer", "value": proxyPort},
			"ip":      map[string]any{"type": "string", "value": "0.0.0.0"},
			"version": map[string]any{"type": "string", "value": *velocity},
		},
		"install": []any{
			map[string]any{"type": "paperdl", "project": "velocity", "minecraftVersion": "${version}", "build": "latest", "target": "velocity.jar"},
		},
		"uninstall": []any{},
		"run": map[string]any{
			"command": "java25 -Xmx384M -jar velocity.jar", "stop": "end",
			"pre": []any{map[string]any{"type": "javadl", "version": "25"}},
		},
		"environment": map[string]any{"type": "host"},
		"query":       map[string]any{"type": "minecraft"},
	}
	_, err := call("PUT", "/api/servers/"+proxyID, def, nil)
	must(err)
	_, err = call("POST", "/api/servers/"+proxyID+"/install?wait", nil, nil)
	must(err)
	velocityToml := `config-version = "2.7"
bind = "0.0.0.0:25577"
motd = "fugu-e2e-proxy"
show-max-players = 100
online-mode = false
force-key-authentication = false
player-info-forwarding-mode = "modern"
forwarding-secret-file = "forwarding.secret"
ping-passthrough = "description"

[servers]
# Fugu adds spun-up servers here.

try = [
]

[forced-hosts]

[advanced]
login-ratelimit = 0

[query]
enabled = false
port = 25577
`
	_, err = call("PUT", "/api/servers/"+proxyID+"/file/velocity.toml", []byte(velocityToml), nil)
	must(err)
	_, err = call("PUT", "/api/servers/"+proxyID+"/file/forwarding.secret", []byte(secret), nil)
	must(err)
	if runtime {
		jar, err := os.ReadFile(*blvJar)
		must(err)
		_, err = call("PUT", "/api/servers/"+proxyID+"/file/plugins?folder=true", nil, nil)
		must(err)
		_, err = call("PUT", "/api/servers/"+proxyID+"/file/plugins/beaconlabsvelocity-1.9.0.jar", jar, nil)
		must(err)
	}
	_, err = call("POST", "/api/servers/"+proxyID+"/start", nil, nil)
	must(err)
	// any answer counts: BeaconLabsVelocity serves its own MOTD
	if _, err := pingUntil(proxyPort, "", 2*time.Minute); err != nil {
		panic(fmt.Errorf("the proxy did not start: %w\n%s", err, consoleTail(proxyID)))
	}
	say("proxy is up on :%d", proxyPort)
}

type jobView struct {
	ID     uint   `json:"id"`
	Status string `json:"status"`
	Steps  []struct {
		Name    string `json:"name"`
		Status  string `json:"status"`
		Message string `json:"message"`
		Log     string `json:"log"`
	} `json:"steps"`
}

func waitJob(id uint, timeout time.Duration) jobView {
	deadline := time.Now().Add(timeout)
	var job jobView
	for {
		_, err := call("GET", fmt.Sprintf("/api/network/jobs/%d", id), nil, &job)
		must(err)
		switch job.Status {
		case "pending", "running":
		default:
			for _, s := range job.Steps {
				say("  step %-45s %-8s %s", s.Name, s.Status, s.Message)
				for _, l := range strings.Split(strings.TrimSpace(s.Log), "\n") {
					if l != "" {
						say("      %s", l)
					}
				}
			}
			return job
		}
		if time.Now().After(deadline) {
			panic(fmt.Errorf("job %d still %s after %s", id, job.Status, timeout))
		}
		time.Sleep(2 * time.Second)
	}
}

func findMember(name string) string {
	var overview struct {
		Members []struct {
			ServerID  string `json:"serverId"`
			ProxyName string `json:"proxyName"`
		} `json:"members"`
	}
	_, err := call("GET", "/api/network", nil, &overview)
	must(err)
	for _, m := range overview.Members {
		if m.ProxyName == name {
			return m.ServerID
		}
	}
	return ""
}

func ping(port int, timeout time.Duration) (string, error) {
	st, err := minequery.NewPinger(minequery.WithTimeout(timeout)).Ping17("127.0.0.1", port)
	if err != nil {
		return "", err
	}
	return st.DescriptionText(), nil
}

func pingUntil(port int, want string, timeout time.Duration) (string, error) {
	deadline := time.Now().Add(timeout)
	for {
		motd, err := ping(port, 3*time.Second)
		if err == nil && strings.Contains(motd, want) {
			return motd, nil
		}
		if time.Now().After(deadline) {
			return motd, fmt.Errorf("no %q within %s (last error: %v)", want, timeout, err)
		}
		time.Sleep(time.Second)
	}
}

// terminalCodes matches the escape sequences of the proxy's JLine console.
var terminalCodes = regexp.MustCompile(`\x1b\[[0-9;?$]*[ -/]*[@-~]|\x1b[=>]|[\r\x07]`)

// consoleSince returns console output newer than epoch and the new epoch.
func consoleSince(id string, epoch int64) (string, int64) {
	var logs struct {
		Epoch int64  `json:"epoch"`
		Logs  []byte `json:"logs"`
	}
	_, _ = call("GET", fmt.Sprintf("/api/servers/%s/console?time=%d", id, epoch), nil, &logs)
	return string(logs.Logs), logs.Epoch
}

func consoleTail(id string) string {
	out, _ := consoleSince(id, 0)
	lines := strings.Split(out, "\n")
	if len(lines) > 40 {
		lines = lines[len(lines)-40:]
	}
	return strings.Join(lines, "\n")
}

// consoleCommand sends a console command and returns what the console printed after it: as soon as a line
// contains want, or after 3 s when want is "".
func consoleCommand(id, command, want string) string {
	_, epoch := consoleSince(id, 0)
	_, err := call("POST", "/api/servers/"+id+"/console", command, nil)
	must(err)
	deadline := time.Now().Add(15 * time.Second)
	if want == "" {
		deadline = time.Now().Add(3 * time.Second)
	}
	var out strings.Builder
	for {
		chunk, next := consoleSince(id, epoch)
		epoch = next
		out.WriteString(chunk)
		if want != "" {
			for _, l := range strings.Split(out.String(), "\n") {
				if strings.Contains(l, want) {
					return strings.TrimSpace(terminalCodes.ReplaceAllString(l, ""))
				}
			}
		}
		if time.Now().After(deadline) {
			if want != "" {
				panic(fmt.Errorf("no %q after %q:\n%s", want, command, out.String()))
			}
			return out.String()
		}
		time.Sleep(500 * time.Millisecond)
	}
}
