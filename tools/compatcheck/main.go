// compatcheck drives a running panel (and, through it, a remote node) over HTTP and websocket. It is used by
// scripts/test/upstream-compat.sh to check that Fugu and upstream PufferPanel binaries can be mixed: a database
// written by one is usable by the other, and a panel of one can manage a node of the other.
//
//	compatcheck <panel url> <email> <password> login
//	compatcheck <panel url> <email> <password> node-create <deployment output file>   (prints NODEID=<id>)
//	compatcheck <panel url> <email> <password> remote <node id>
//
// Exits with status 1 on the first failed check.
package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/gorilla/websocket"
	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

type checker struct {
	base   string
	client *http.Client
	jar    http.CookieJar

	email    string
	password string
}

func fail(format string, a ...any) {
	fmt.Printf("FAIL: "+format+"\n", a...)
	os.Exit(1)
}

// call does a request and fails unless the status matches want (0 accepts any 2xx)
func (c *checker) call(method, path string, body any, want int) []byte {
	var r io.Reader
	switch b := body.(type) {
	case nil:
	case string:
		r = strings.NewReader(b)
	default:
		d, err := json.Marshal(b)
		if err != nil {
			fail("encoding body: %s", err)
		}
		r = bytes.NewReader(d)
	}
	req, err := http.NewRequest(method, c.base+path, r)
	if err != nil {
		fail("%s %s: %s", method, path, err)
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := c.client.Do(req)
	if err != nil {
		fail("%s %s: %s", method, path, err)
	}
	defer res.Body.Close()
	data, _ := io.ReadAll(res.Body)
	if (want == 0 && res.StatusCode/100 != 2) || (want != 0 && res.StatusCode != want) {
		fail("%s %s: status %d (want %d): %s", method, path, res.StatusCode, want, data)
	}
	fmt.Printf("ok   %s %s -> %d %s\n", method, path, res.StatusCode, truncate(string(data)))
	return data
}

func truncate(s string) string {
	s = strings.ReplaceAll(s, "\n", " ")
	if len(s) > 200 {
		return s[:200] + "..."
	}
	return s
}

func main() {
	if len(os.Args) < 5 {
		fmt.Println("usage: compatcheck <panel url> <email> <password> login|node-create <file>|remote <node id>")
		os.Exit(2)
	}
	jar, _ := cookiejar.New(nil)
	c := &checker{base: strings.TrimSuffix(os.Args[1], "/"), client: &http.Client{Jar: jar, Timeout: time.Minute}, jar: jar}

	c.email, c.password = os.Args[2], os.Args[3]
	c.login()

	switch os.Args[4] {
	case "login":
		c.call("GET", "/api/self", nil, http.StatusOK)
		c.call("GET", "/api/servers", nil, http.StatusOK)
		c.call("GET", "/api/nodes", nil, http.StatusOK)
		c.call("GET", "/api/settings/panel.settings.companyName", nil, http.StatusOK)
	case "node-create":
		if len(os.Args) < 6 {
			fail("node-create needs an output file")
		}
		c.createNode(os.Args[5])
	case "remote":
		if len(os.Args) < 6 {
			fail("remote needs a node id")
		}
		c.remoteServer(os.Args[5])
	default:
		fail("unknown mode %s", os.Args[4])
	}
	fmt.Println("PASS")
}

// login checks the session cookies, which the panel UI depends on
func (c *checker) login() {
	c.call("POST", "/auth/login", map[string]string{"email": c.email, "password": c.password}, http.StatusOK)
	u, _ := url.Parse(c.base)
	names := map[string]bool{}
	for _, cookie := range c.jar.Cookies(u) {
		names[cookie.Name] = true
	}
	for _, name := range []string{"puffer_auth", "puffer_auth_expires"} {
		if !names[name] {
			fail("login did not set the %s cookie", name)
		}
	}
	fmt.Println("ok   cookies puffer_auth, puffer_auth_expires")
}

func (c *checker) createNode(output string) {
	c.call("POST", "/api/nodes", map[string]any{
		"name": "remote", "publicHost": "127.0.0.1", "privateHost": "127.0.0.1",
		"publicPort": 8090, "privatePort": 8090, "sftpPort": 5658,
	}, http.StatusOK)

	var nodes []struct {
		ID    uint `json:"id"`
		Local bool `json:"isLocal"`
	}
	if err := json.Unmarshal(c.call("GET", "/api/nodes", nil, http.StatusOK), &nodes); err != nil {
		fail("node list: %s", err)
	}
	var id uint
	for _, n := range nodes {
		if !n.Local {
			id = n.ID
		}
	}
	if id == 0 {
		fail("remote node not found")
	}
	deployment := c.call("GET", fmt.Sprintf("/api/nodes/%d/deployment", id), nil, http.StatusOK)
	if err := os.WriteFile(output, deployment, 0600); err != nil {
		fail("writing deployment: %s", err)
	}
	fmt.Printf("NODEID=%d\n", id)
}

// remoteServer creates a server on a remote node, uses the file manager and SFTP, starts it and reads its console, status
// and stats from the websocket the panel proxies from the node, then removes it again.
func (c *checker) remoteServer(node string) {
	const sid = "compat01"
	c.call("GET", "/api/nodes/"+node+"/features", nil, http.StatusOK)

	definition := `{"node": ` + node + `, "type": "compat", "display": "compat", "name": "compat",
		"environment": {"type": "host"}, "data": {}, "install": [],
		"run": {"command": "sh tick.sh", "stop": "stop"}}`
	c.call("PUT", "/api/servers/"+sid, definition, http.StatusOK)
	server := c.call("GET", "/api/servers/"+sid, nil, http.StatusOK)
	if !strings.Contains(string(server), `"isLocal":false`) {
		fail("server is not on the remote node: %s", server)
	}
	c.call("GET", "/api/servers/"+sid+"/definition", nil, http.StatusOK)

	c.call("PUT", "/api/servers/"+sid+"/file/hello.txt", "hello compat", http.StatusNoContent)
	c.call("PUT", "/api/servers/"+sid+"/file/tick.sh", "while true; do echo compat-tick; sleep 1; done\n", http.StatusNoContent)
	list := c.call("GET", "/api/servers/"+sid+"/file/", nil, http.StatusOK)
	if !strings.Contains(string(list), `{"name":"hello.txt","modifyTime":`) || !strings.Contains(string(list), `"size":12,"isFile":true,"extension":".txt"}`) {
		fail("file list does not describe hello.txt as before: %s", list)
	}
	if got := c.call("GET", "/api/servers/"+sid+"/file/hello.txt", nil, http.StatusOK); string(got) != "hello compat" {
		fail("file content: %q", got)
	}

	c.sftpRead(sid, "hello.txt", "hello compat")

	u, _ := url.Parse(c.base)
	header := http.Header{}
	for _, cookie := range c.jar.Cookies(u) {
		header.Add("Cookie", cookie.Name+"="+cookie.Value)
	}
	conn, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(c.base, "http")+"/api/servers/"+sid+"/socket", header)
	if err != nil {
		fail("websocket dial: %s", err)
	}
	defer conn.Close()

	//the panel dials the node in the background, give it a moment so the status change is not missed
	time.Sleep(2 * time.Second)
	c.call("POST", "/api/servers/"+sid+"/start", nil, 0)

	_ = conn.SetReadDeadline(time.Now().Add(30 * time.Second))
	seen := map[string]bool{}
	for !(seen["console"] && seen["status"] && seen["stat"]) {
		_, msg, err := conn.ReadMessage()
		if err != nil {
			fail("websocket read (seen %v): %s", seen, err)
		}
		var m struct {
			Type string          `json:"type"`
			Data json.RawMessage `json:"data"`
		}
		if err = json.Unmarshal(msg, &m); err != nil {
			fail("websocket message is not json: %s", msg)
		}
		switch m.Type {
		case "console":
			var logs struct {
				Epoch *int64 `json:"epoch"`
				Logs  []byte `json:"logs"`
			}
			if err = json.Unmarshal(m.Data, &logs); err != nil || logs.Epoch == nil {
				fail("console message format: %s", msg)
			}
			if !strings.Contains(string(logs.Logs), "compat-tick") {
				continue
			}
		case "status":
			var status struct {
				Running    *bool `json:"running"`
				Installing *bool `json:"installing"`
			}
			if err = json.Unmarshal(m.Data, &status); err != nil || status.Running == nil || status.Installing == nil {
				fail("status message format: %s", msg)
			}
		case "stat":
			var stat struct {
				Cpu    *float64 `json:"cpu"`
				Memory *float64 `json:"memory"`
			}
			if err = json.Unmarshal(m.Data, &stat); err != nil || stat.Cpu == nil || stat.Memory == nil {
				fail("stat message format: %s", msg)
			}
		default:
			fail("unknown websocket message type: %s", msg)
		}
		if !seen[m.Type] {
			fmt.Printf("ok   websocket %s: %s\n", m.Type, truncate(string(msg)))
		}
		seen[m.Type] = true
	}

	c.call("GET", "/api/servers/"+sid+"/status", nil, http.StatusOK)
	c.call("POST", "/api/servers/"+sid+"/kill", nil, 0)
	time.Sleep(time.Second)
	c.call("DELETE", "/api/servers/"+sid, nil, 0)
}

// sftpRead reads a file over the node's SFTP server, which authenticates the user against the panel
func (c *checker) sftpRead(sid, name, want string) {
	sshConn, err := ssh.Dial("tcp", "127.0.0.1:5658", &ssh.ClientConfig{
		User:            c.email + "#" + sid,
		Auth:            []ssh.AuthMethod{ssh.Password(c.password)},
		HostKeyCallback: ssh.InsecureIgnoreHostKey(),
		Timeout:         30 * time.Second,
	})
	if err != nil {
		fail("sftp login: %s", err)
	}
	defer sshConn.Close()
	client, err := sftp.NewClient(sshConn)
	if err != nil {
		fail("sftp session: %s", err)
	}
	defer client.Close()
	f, err := client.Open(name)
	if err != nil {
		fail("sftp open %s: %s", name, err)
	}
	defer f.Close()
	data, err := io.ReadAll(f)
	if err != nil || string(data) != want {
		fail("sftp read %s: %q %v", name, data, err)
	}
	fmt.Printf("ok   sftp read %s on the node\n", name)
}
