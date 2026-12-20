// movecheck drives a running panel with two nodes through server moves (docs/features/server-move.md): it moves
// a running server with files, a task and a backup from the panel's local node to a remote node, checks every
// piece arrived, rolls the move back, moves the server again onto the copy the rollback left, removes the old
// copy and deletes the server. scripts/test/server-move-e2e.sh runs it against real fugu processes.
//
//	movecheck <panel url> <email> <password> <remote node id> <user email> <user password>
//
// Between steps it prints "STATE <name>" and waits for a line on stdin, so the script can look at the nodes'
// data folders. Exits with status 1 on the first failed check.
package main

import (
	"bufio"
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"os"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

const sid = "move0001"

type checker struct {
	base   string
	client *http.Client
}

func fail(format string, a ...any) {
	fmt.Printf("FAIL: "+format+"\n", a...)
	os.Exit(1)
}

func newChecker(base, email, password string) *checker {
	jar, _ := cookiejar.New(nil)
	c := &checker{base: strings.TrimSuffix(base, "/"), client: &http.Client{Jar: jar, Timeout: 2 * time.Minute}}
	c.call("POST", "/auth/login", map[string]string{"email": email, "password": password}, http.StatusOK)
	return c
}

func (c *checker) do(method, path string, body any) (int, []byte) {
	var r io.Reader
	switch b := body.(type) {
	case nil:
	case string:
		r = strings.NewReader(b)
	case []byte:
		r = bytes.NewReader(b)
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
	return res.StatusCode, data
}

// call fails unless the status matches want (0 accepts any 2xx)
func (c *checker) call(method, path string, body any, want int) []byte {
	code, data := c.do(method, path, body)
	if (want == 0 && code/100 != 2) || (want != 0 && code != want) {
		fail("%s %s: status %d (want %d): %s", method, path, code, want, data)
	}
	shown := string(data)
	if !utf8.Valid(data) {
		shown = fmt.Sprintf("<%d bytes>", len(data))
	}
	fmt.Printf("ok   %s %s -> %d %s\n", method, path, code, truncate(shown))
	return data
}

func truncate(s string) string {
	s = strings.ReplaceAll(s, "\n", " ")
	if len(s) > 160 {
		return s[:160] + "..."
	}
	return s
}

func decode[T any](data []byte) T {
	var v T
	if err := json.Unmarshal(data, &v); err != nil {
		fail("decoding %s: %s", truncate(string(data)), err)
	}
	return v
}

type move struct {
	ID            uint     `json:"id"`
	Kind          string   `json:"kind"`
	Status        string   `json:"status"`
	Step          string   `json:"step"`
	Error         string   `json:"error"`
	Warnings      []string `json:"warnings"`
	Log           []string `json:"log"`
	SourceNodeID  uint     `json:"sourceNodeId"`
	TargetNodeID  uint     `json:"targetNodeId"`
	SourceState   string   `json:"sourceState"`
	ArchiveSize   int64    `json:"archiveSize"`
	ArchiveSha256 string   `json:"archiveSha256"`
	BackupsTotal  int      `json:"backupsTotal"`
	BackupsCopied int      `json:"backupsCopied"`
	CanRollback   bool     `json:"canRollback"`
	CanCleanup    bool     `json:"canCleanup"`
	WasRunning    bool     `json:"wasRunning"`
}

type check struct {
	Ready          bool     `json:"ready"`
	Problems       []string `json:"problems"`
	Warnings       []string `json:"warnings"`
	Running        *bool    `json:"running"`
	Backups        int      `json:"backups"`
	ReplacesMoveID *uint    `json:"replacesMoveId"`
}

var stdin = bufio.NewReader(os.Stdin)

// state lets the script check the nodes' data folders
func state(name string) {
	fmt.Printf("STATE %s\n", name)
	if _, err := stdin.ReadString('\n'); err != nil {
		fail("waiting for the script after %s: %s", name, err)
	}
}

func main() {
	if len(os.Args) < 7 {
		fmt.Println("usage: movecheck <panel url> <email> <password> <remote node id> <user email> <user password>")
		os.Exit(2)
	}
	c := newChecker(os.Args[1], os.Args[2], os.Args[3])
	remote, err := strconv.ParseUint(os.Args[4], 10, 32)
	if err != nil {
		fail("node id: %s", err)
	}
	node := uint(remote)

	// --- a running server with files, a task and a backup on the local node
	definition := `{"node": 0, "type": "movetest", "display": "move test", "name": "movetest",
		"environment": {"type": "host"}, "data": {}, "install": [],
		"run": {"command": "sh tick.sh", "stop": "stop", "autostart": true, "autorestart": true}}`
	c.call("PUT", "/api/servers/"+sid, definition, http.StatusOK)
	c.call("PUT", "/api/servers/"+sid+"/file/hello.txt", "hello move", http.StatusNoContent)
	c.call("PUT", "/api/servers/"+sid+"/file/tick.sh", "(while true; do echo move-tick; sleep 1; done) &\nwhile read -r line; do [ \"$line\" = stop ] && kill $! && exit 0; done\n", http.StatusNoContent)
	big := make([]byte, 6<<20)
	_, _ = rand.Read(big)
	bigSum := sha(big)
	c.call("PUT", "/api/servers/"+sid+"/file/world?folder=true", nil, 0)
	c.call("PUT", "/api/servers/"+sid+"/file/world/region.bin", big, http.StatusNoContent)
	task := map[string]any{"name": "nightly", "cronSchedule": "0 4 * * *", "operations": []map[string]any{{"type": "command", "commands": []string{"say hi"}}}}
	c.call("PUT", "/api/servers/"+sid+"/tasks/nightly", task, 0)
	c.call("POST", "/api/servers/"+sid+"/backup/create?name=before-move", nil, 0)
	waitFor("the backup", func() bool {
		return len(decode[[]map[string]any](c.call("GET", "/api/servers/"+sid+"/backup", nil, http.StatusOK))) == 1
	})
	// the backup's record exists before its archive is done; the server cannot start meanwhile
	waitFor("the backup to finish", func() bool {
		code, data := c.do("POST", "/api/servers/"+sid+"/start?wait", nil)
		if code/100 != 2 && !strings.Contains(string(data), "ErrBackupInProgress") {
			fail("start: %d %s", code, data)
		}
		return code/100 == 2
	})
	c.waitRunning("the server to run")

	// --- users without the panel's admin scope see nothing of moves, not even with server.admin on the server
	created := decode[struct {
		ID uint `json:"id"`
	}](c.call("POST", "/api/users", map[string]any{"username": "moveuser", "email": os.Args[5], "password": os.Args[6]}, 0))
	c.call("PUT", fmt.Sprintf("/api/users/%d/perms", created.ID), map[string]any{"scopes": []string{"login"}}, 0)
	c.call("PUT", "/api/servers/"+sid+"/user/"+os.Args[5], map[string]any{"scopes": []string{"server.admin", "server.view"}}, 0)
	user := newChecker(os.Args[1], os.Args[5], os.Args[6])
	for _, r := range [][2]string{{"GET", "/api/moves"}, {"POST", "/api/moves/check"}, {"POST", "/api/moves"}} {
		if code, _ := user.do(r[0], r[1], map[string]any{"serverId": sid, "nodeId": node}); code != http.StatusForbidden {
			fail("user without admin: %s %s answered %d, want 403", r[0], r[1], code)
		}
	}
	fmt.Println("ok   a server user (server.admin) gets 403 on /api/moves")

	// --- move it to the remote node
	chk := decode[check](c.call("POST", "/api/moves/check", map[string]any{"serverId": sid, "nodeId": node}, http.StatusOK))
	if !chk.Ready || chk.Running == nil || !*chk.Running || chk.Backups != 1 {
		fail("check: %+v", chk)
	}
	m := decode[move](c.call("POST", "/api/moves", map[string]any{"serverId": sid, "nodeId": node}, http.StatusAccepted))
	// while it moves, changes are refused
	if code, data := c.do("PUT", "/api/servers/"+sid+"/file/late.txt", "late"); code != http.StatusConflict && !c.finished(m.ID) {
		fail("writing a file during the move answered %d: %s", code, data)
	}
	m = c.wait(m.ID)
	if m.Status != "success" || m.SourceState != "parked" || !m.CanRollback || !m.CanCleanup || m.BackupsCopied != 1 || m.ArchiveSha256 == "" {
		fail("move: %+v", m)
	}
	c.expectNode(node)
	c.waitRunning("the server to run on the remote node")
	c.expectFile("hello.txt", "hello move")
	if got := sha(c.call("GET", "/api/servers/"+sid+"/file/world/region.bin", nil, http.StatusOK)); got != bigSum {
		fail("world/region.bin differs after the move")
	}
	tasks := string(c.call("GET", "/api/servers/"+sid+"/tasks", nil, http.StatusOK))
	if !strings.Contains(tasks, "nightly") || !strings.Contains(tasks, "0 4 * * *") {
		fail("the task did not move: %s", tasks)
	}
	backups := decode[[]struct {
		ID uint `json:"id"`
	}](c.call("GET", "/api/servers/"+sid+"/backup", nil, http.StatusOK))
	if len(backups) != 1 {
		fail("backups after the move: %d", len(backups))
	}
	c.call("GET", fmt.Sprintf("/api/servers/%s/backup/download/%d", sid, backups[0].ID), nil, http.StatusOK)
	state("moved")

	// --- a change on the new node, then roll back: the old copy comes back as it was
	c.call("PUT", "/api/servers/"+sid+"/file/hello.txt", "changed on remote", http.StatusNoContent)
	rb := decode[move](c.call("POST", fmt.Sprintf("/api/moves/%d/rollback", m.ID), map[string]any{}, http.StatusAccepted))
	rb = c.wait(rb.ID)
	if rb.Status != "success" || rb.Kind != "rollback" {
		fail("rollback: %+v", rb)
	}
	c.expectNode(0)
	c.expectFile("hello.txt", "hello move")
	c.waitRunning("the server to run on the local node again")
	m = decode[move](c.call("GET", fmt.Sprintf("/api/moves/%d", m.ID), nil, http.StatusOK))
	if m.SourceState != "restored" || m.CanRollback {
		fail("the rolled back move: %+v", m)
	}
	state("rolled-back")

	// --- move again: the copy the rollback left on the remote node is replaced
	chk = decode[check](c.call("POST", "/api/moves/check", map[string]any{"serverId": sid, "nodeId": node}, http.StatusOK))
	if !chk.Ready || chk.ReplacesMoveID == nil || *chk.ReplacesMoveID != rb.ID {
		fail("check of the second move: %+v", chk)
	}
	m2 := decode[move](c.call("POST", "/api/moves", map[string]any{"serverId": sid, "nodeId": node, "start": false}, http.StatusAccepted))
	m2 = c.wait(m2.ID)
	if m2.Status != "success" {
		fail("second move: %+v", m2)
	}
	c.expectNode(node)
	c.expectFile("hello.txt", "hello move")
	if c.running() {
		fail("start=false: the server runs on the remote node")
	}
	rb = decode[move](c.call("GET", fmt.Sprintf("/api/moves/%d", rb.ID), nil, http.StatusOK))
	if rb.SourceState != "replaced" {
		fail("the rollback's copy was not marked replaced: %+v", rb)
	}

	// --- the old copy cannot be removed where the server lives, but can where it does not
	code, data := c.do("POST", fmt.Sprintf("/api/moves/%d/cleanup", m.ID), nil)
	if code != http.StatusConflict {
		fail("cleanup of a move whose copy is gone answered %d: %s", code, data)
	}
	m2 = decode[move](c.call("POST", fmt.Sprintf("/api/moves/%d/cleanup", m2.ID), nil, http.StatusOK))
	if m2.SourceState != "removed" || m2.CanRollback {
		fail("cleanup: %+v", m2)
	}
	state("cleaned-up")

	c.call("DELETE", "/api/servers/"+sid, nil, 0)
	fmt.Println("PASS")
}

func sha(b []byte) string {
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}

func waitFor(what string, ok func() bool) {
	deadline := time.Now().Add(2 * time.Minute)
	for !ok() {
		if time.Now().After(deadline) {
			fail("timed out waiting for %s", what)
		}
		time.Sleep(500 * time.Millisecond)
	}
}

func (c *checker) finished(id uint) bool {
	m := decode[move](c.call("GET", fmt.Sprintf("/api/moves/%d", id), nil, http.StatusOK))
	return m.Status != "running"
}

func (c *checker) wait(id uint) move {
	var m move
	last := ""
	waitFor(fmt.Sprintf("move %d", id), func() bool {
		_, data := c.do("GET", fmt.Sprintf("/api/moves/%d", id), nil)
		m = decode[move](data)
		if m.Step != last {
			fmt.Printf("     move %d: %s\n", id, m.Step)
			last = m.Step
		}
		return m.Status != "running"
	})
	if m.Status != "success" {
		fmt.Println(strings.Join(m.Log, "\n"))
	}
	return m
}

// waitRunning waits until the server runs and prints its status and console when it does not
func (c *checker) waitRunning(what string) {
	deadline := time.Now().Add(time.Minute)
	for !c.running() {
		if time.Now().After(deadline) {
			_, status := c.do("GET", "/api/servers/"+sid+"/status", nil)
			_, console := c.do("GET", "/api/servers/"+sid+"/console", nil)
			fail("timed out waiting for %s: status %s, console %s", what, status, console)
		}
		time.Sleep(500 * time.Millisecond)
	}
}

func (c *checker) running() bool {
	code, data := c.do("GET", "/api/servers/"+sid+"/status", nil)
	if code != http.StatusOK {
		return false
	}
	return decode[struct {
		Running bool `json:"running"`
	}](data).Running
}

// expectNode checks the server's node: the view hides node ids, but tells local from remote
func (c *checker) expectNode(node uint) {
	s := decode[struct {
		Server struct {
			Node *struct {
				Local bool `json:"isLocal"`
			} `json:"node"`
		} `json:"server"`
	}](c.call("GET", "/api/servers/"+sid, nil, http.StatusOK))
	if s.Server.Node == nil {
		fail("the server view has no node")
	}
	if s.Server.Node.Local != (node == 0) {
		fail("the server is on the wrong node (isLocal %v, want node %d)", s.Server.Node.Local, node)
	}
}

func (c *checker) expectFile(name, want string) {
	if got := string(c.call("GET", "/api/servers/"+sid+"/file/"+name, nil, http.StatusOK)); got != want {
		fail("%s: %q, want %q", name, got, want)
	}
}
