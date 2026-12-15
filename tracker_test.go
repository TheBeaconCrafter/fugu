package pufferpanel

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

// trackerHarness serves websockets that are registered to a tracker, and connects clients to it.
type trackerHarness struct {
	tb      testing.TB
	tracker *Tracker
	server  *httptest.Server
	sockets chan *Socket
}

func newTrackerHarness(tb testing.TB) *trackerHarness {
	h := &trackerHarness{tb: tb, tracker: CreateTracker(), sockets: make(chan *Socket, 100)}
	upgrader := websocket.Upgrader{}
	h.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			tb.Error(err)
			return
		}
		socket := Create(conn)
		h.tracker.Register(socket)
		h.sockets <- socket
	}))
	tb.Cleanup(h.server.Close)
	return h
}

func (h *trackerHarness) connect() (*websocket.Conn, *Socket) {
	conn, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(h.server.URL, "http"), nil)
	if err != nil {
		h.tb.Fatal(err)
	}
	h.tb.Cleanup(func() { _ = conn.Close() })
	return conn, <-h.sockets
}

func (h *trackerHarness) count() int {
	h.tracker.locker.Lock()
	defer h.tracker.locker.Unlock()
	return len(h.tracker.sockets)
}

// readLogs reads n console messages and returns their text.
func readLogs(conn *websocket.Conn, n int) ([]string, error) {
	result := make([]string, 0, n)
	_ = conn.SetReadDeadline(time.Now().Add(30 * time.Second))
	for len(result) < n {
		var msg struct {
			Type string     `json:"type"`
			Data ServerLogs `json:"data"`
		}
		_, data, err := conn.ReadMessage()
		if err != nil {
			return result, err
		}
		if err = json.Unmarshal(data, &msg); err != nil {
			return result, err
		}
		result = append(result, string(msg.Data.Logs))
	}
	return result, nil
}

func TestTracker_DeliversInOrderToEveryClient(t *testing.T) {
	h := newTrackerHarness(t)
	const clients = 5
	const messages = 500

	conns := make([]*websocket.Conn, clients)
	for i := range conns {
		conns[i], _ = h.connect()
	}

	var wg sync.WaitGroup
	results := make([][]string, clients)
	errs := make([]error, clients)
	for i, conn := range conns {
		wg.Add(1)
		go func(i int, conn *websocket.Conn) {
			defer wg.Done()
			results[i], errs[i] = readLogs(conn, messages)
		}(i, conn)
	}

	buf := make([]byte, 0, 16)
	for i := 0; i < messages; i++ {
		//the caller may reuse its buffer as soon as Write returns, like the process output does
		buf = strconv.AppendInt(buf[:0], int64(i), 10)
		n, err := h.tracker.Write(buf)
		if err != nil || n != len(buf) {
			t.Fatalf("write returned %d, %v", n, err)
		}
	}
	wg.Wait()

	for i := range conns {
		if errs[i] != nil {
			t.Fatalf("client %d: %v", i, errs[i])
		}
		for k, v := range results[i] {
			if v != strconv.Itoa(k) {
				t.Fatalf("client %d: message %d was %q, messages must arrive in the order they were written", i, k, v)
			}
		}
	}
}

func TestTracker_DropsClosedSockets(t *testing.T) {
	h := newTrackerHarness(t)
	alive, _ := h.connect()
	dead, deadSocket := h.connect()
	if h.count() != 2 {
		t.Fatalf("expected 2 sockets, got %d", h.count())
	}

	_ = dead.Close()
	_ = deadSocket.Close()

	deadline := time.Now().Add(10 * time.Second)
	for h.count() != 1 {
		if time.Now().After(deadline) {
			t.Fatalf("closed socket was never removed, %d sockets tracked", h.count())
		}
		_, _ = h.tracker.Write([]byte("ping"))
		time.Sleep(10 * time.Millisecond)
	}

	//the remaining client still gets messages
	_, _ = h.tracker.Write([]byte("last"))
	_ = alive.SetReadDeadline(time.Now().Add(10 * time.Second))
	for {
		logs, err := readLogs(alive, 1)
		if err != nil {
			t.Fatal(err)
		}
		if logs[0] == "last" {
			break
		}
	}
}

func TestTracker_WriteMessageFormat(t *testing.T) {
	h := newTrackerHarness(t)
	conn, _ := h.connect()

	if err := h.tracker.WriteMessage(Transmission{Type: MessageTypeStatus, Message: ServerRunning{Running: true}}); err != nil {
		t.Fatal(err)
	}
	_ = conn.SetReadDeadline(time.Now().Add(10 * time.Second))
	_, data, err := conn.ReadMessage()
	if err != nil {
		t.Fatal(err)
	}
	if want := `{"data":{"running":true,"installing":false},"type":"status"}`; string(data) != want {
		t.Fatalf("got %s, want %s", data, want)
	}
}

// BenchmarkTrackerConsole broadcasts console lines to 10 connected clients, measured until every client
// received every line.
func BenchmarkTrackerConsole(b *testing.B) {
	h := newTrackerHarness(b)
	const clients = 10
	conns := make([]*websocket.Conn, clients)
	for i := range conns {
		conns[i], _ = h.connect()
	}
	line := []byte("[12:00:00] [Server thread/INFO]: Player joined the game, preparing spawn area 42%\n")

	b.ReportAllocs()
	b.ResetTimer()
	var wg sync.WaitGroup
	for _, conn := range conns {
		wg.Add(1)
		go func(conn *websocket.Conn) {
			defer wg.Done()
			if _, err := readLogs(conn, b.N); err != nil {
				b.Error(err)
			}
		}(conn)
	}
	for i := 0; i < b.N; i++ {
		_, _ = h.tracker.Write(line)
	}
	wg.Wait()
}

func TestTracker_DropsSocketWhenClientLeaves(t *testing.T) {
	h := newTrackerHarness(t)
	_, _ = h.connect()
	leaving, socket := h.connect()
	go socket.ReadUntilClosed()

	//a clean close by the client is seen by the read loop, without any write failing first
	_ = leaving.WriteMessage(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.CloseNormalClosure, ""))
	_ = leaving.Close()
	deadline := time.Now().Add(10 * time.Second)
	for !socket.isClosed() {
		if time.Now().After(deadline) {
			t.Fatal("socket was not closed after the client left")
		}
		time.Sleep(10 * time.Millisecond)
	}

	_, _ = h.tracker.Write([]byte("hello"))
	if h.count() != 1 {
		t.Fatalf("expected 1 socket, got %d", h.count())
	}
	if _, err := socket.Write([]byte("x")); err == nil {
		t.Fatal("writing to a closed socket must fail")
	}
}

func TestTracker_DropsClientThatDoesNotRead(t *testing.T) {
	h := newTrackerHarness(t)
	reader, _ := h.connect()
	_, stuck := h.connect() //never reads

	go func() {
		for {
			if _, _, err := reader.ReadMessage(); err != nil {
				return
			}
		}
	}()

	chunk := []byte(strings.Repeat("x", 64*1024))
	deadline := time.Now().Add(20 * time.Second)
	for h.count() != 1 {
		if time.Now().After(deadline) {
			t.Fatalf("client that does not read was never dropped, %d sockets tracked", h.count())
		}
		start := time.Now()
		_, _ = h.tracker.Write(chunk)
		if time.Since(start) > time.Second {
			t.Fatal("a stuck client must not block the writer")
		}
		//pace the writes so the reading client keeps up even on a busy machine (go test ./... runs packages
		//in parallel); the stuck client still passes socketMaxPending in well under a second
		time.Sleep(2 * time.Millisecond)
	}
	if !stuck.isClosed() {
		t.Fatal("dropped socket should be closed")
	}
}

func TestTracker_HasListeners(t *testing.T) {
	h := newTrackerHarness(t)
	if h.tracker.HasListeners() {
		t.Fatal("empty tracker has no listeners")
	}
	_, first := h.connect()
	_, second := h.connect()
	if !h.tracker.HasListeners() {
		t.Fatal("tracker has listeners")
	}

	_ = first.Close()
	if !h.tracker.HasListeners() || h.count() != 1 {
		t.Fatalf("one listener left, %d tracked", h.count())
	}
	_ = second.Close()
	if h.tracker.HasListeners() || h.count() != 0 {
		t.Fatalf("no listener left, %d tracked", h.count())
	}
}
