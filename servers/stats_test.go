package servers

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/pufferpanel/pufferpanel/v3"
)

// statsCountingEnv is an environment that only counts how often stats are collected.
type statsCountingEnv struct {
	statCalls atomic.Int32
}

func (s *statsCountingEnv) ExecuteAsyncImpl(*pufferpanel.Environment, pufferpanel.ExecutionData) error {
	return nil
}
func (s *statsCountingEnv) KillImpl(*pufferpanel.Environment) error          { return nil }
func (s *statsCountingEnv) SendCodeImpl(*pufferpanel.Environment, int) error { return nil }
func (s *statsCountingEnv) GetUidImpl(*pufferpanel.Environment) int          { return 0 }
func (s *statsCountingEnv) GetGidImpl(*pufferpanel.Environment) int          { return 0 }
func (s *statsCountingEnv) IsRunningImpl(*pufferpanel.Environment) (bool, error) {
	return true, nil
}
func (s *statsCountingEnv) GetStatsImpl(*pufferpanel.Environment) (*pufferpanel.ServerStats, error) {
	s.statCalls.Add(1)
	return &pufferpanel.ServerStats{Cpu: 1, Memory: 2}, nil
}

func TestSendStatsForServers_OnlyWithListeners(t *testing.T) {
	sockets := make(chan *pufferpanel.Socket, 1)
	upgrader := websocket.Upgrader{}
	httpServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			t.Error(err)
			return
		}
		sockets <- pufferpanel.Create(conn)
	}))
	defer httpServer.Close()

	newServer := func() (*Server, *statsCountingEnv) {
		impl := &statsCountingEnv{}
		return &Server{RunningEnvironment: &pufferpanel.Environment{
			StatsTracker:   pufferpanel.CreateTracker(),
			Implementation: impl,
		}}, impl
	}
	watched, watchedImpl := newServer()
	unwatched, unwatchedImpl := newServer()

	previous := allServers
	allServers = []*Server{watched, unwatched}
	defer func() { allServers = previous }()

	client, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(httpServer.URL, "http"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	socket := <-sockets
	watched.RunningEnvironment.AddStatsListener(socket)

	SendStatsForServers()

	if got := watchedImpl.statCalls.Load(); got != 1 {
		t.Fatalf("stats of a watched server collected %d times, want 1", got)
	}
	if got := unwatchedImpl.statCalls.Load(); got != 0 {
		t.Fatalf("stats of a server without listeners collected %d times, want 0", got)
	}

	_ = client.SetReadDeadline(time.Now().Add(10 * time.Second))
	_, data, err := client.ReadMessage()
	if err != nil {
		t.Fatal(err)
	}
	if want := `{"data":{"cpu":1,"memory":2},"type":"stat"}`; string(data) != want {
		t.Fatalf("got %s, want %s", data, want)
	}

	//once the listener is gone, stats are no longer collected
	_ = socket.Close()
	SendStatsForServers()
	if got := watchedImpl.statCalls.Load(); got != 1 {
		t.Fatalf("stats collected %d times after the listener left, want 1", got)
	}
}
