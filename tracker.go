package pufferpanel

import (
	"encoding/json"
	"errors"
	"github.com/gorilla/websocket"
	"github.com/pufferpanel/pufferpanel/v3/logging"
	"io"
	"sync"
	"time"
)

const (
	// socketWriteTimeout is how long a single websocket write may take before the client is considered gone.
	socketWriteTimeout = 30 * time.Second
	// socketMaxPending is how many bytes may wait for a slow client before it is disconnected. The panel
	// reconnects on its own and reloads the console, a stuck client must not grow the daemon's memory forever.
	socketMaxPending = 16 * 1024 * 1024
)

var errSocketClosed = errors.New("socket closed")

type Tracker struct {
	sockets []*Socket
	locker  sync.Mutex
}

func CreateTracker() *Tracker {
	return &Tracker{sockets: make([]*Socket, 0)}
}

func (ws *Tracker) Register(conn *Socket) {
	ws.locker.Lock()
	defer ws.locker.Unlock()
	ws.sockets = append(ws.sockets, conn)
}

// WriteMessage sends a message to every registered socket. The message is encoded once and queued on each
// socket, so a slow client never blocks the caller (usually the server's output) or the other clients, and
// every client receives messages in the order they were written. Sockets that failed are dropped.
func (ws *Tracker) WriteMessage(msg Transmission) error {
	d, err := json.Marshal(&msg)
	if err != nil {
		return err
	}
	ws.locker.Lock()
	defer ws.locker.Unlock()

	alive := ws.sockets[:0]
	for _, conn := range ws.sockets {
		if conn.enqueue(d) {
			alive = append(alive, conn)
		}
	}
	//clear the dropped tail so closed sockets can be collected
	for i := len(alive); i < len(ws.sockets); i++ {
		ws.sockets[i] = nil
	}
	ws.sockets = alive

	return nil
}

// HasListeners reports if any open socket is registered. Closed sockets are dropped on the way, so callers can
// skip producing messages (like collecting stats) that nobody would receive.
func (ws *Tracker) HasListeners() bool {
	ws.locker.Lock()
	defer ws.locker.Unlock()

	alive := ws.sockets[:0]
	for _, conn := range ws.sockets {
		if !conn.isClosed() {
			alive = append(alive, conn)
		}
	}
	for i := len(alive); i < len(ws.sockets); i++ {
		ws.sockets[i] = nil
	}
	ws.sockets = alive
	return len(alive) > 0
}

func (ws *Tracker) Write(source []byte) (n int, e error) {
	packet := ServerLogs{Logs: source}
	e = ws.WriteMessage(Transmission{
		Message: packet,
		Type:    MessageTypeLog,
	})
	n = len(source)
	return
}

func Create(ws *websocket.Conn) *Socket {
	return &Socket{conn: ws}
}

type Socket struct {
	conn   *websocket.Conn
	locker sync.Mutex
	io.WriteCloser

	//queue of encoded messages waiting for the writer goroutine, guarded by queueLock
	queueLock sync.Mutex
	queue     [][]byte
	pending   int
	writing   bool
	closed    bool
	closeOnce sync.Once
}

func (s *Socket) WriteMessage(msg Transmission) error {
	return s.WriteJSON(&msg)
}

// Write sends data to the client right away, bypassing the queue used by trackers.
func (s *Socket) Write(data []byte) (int, error) {
	if s.isClosed() {
		return 0, errSocketClosed
	}
	err := s.writeFrame(data)
	if err != nil {
		s.fail(err)
		return 0, err
	}
	return len(data), nil
}

func (s *Socket) WriteJSON(data interface{}) error {
	d, err := json.Marshal(data)
	if err != nil {
		return err
	}
	_, err = s.Write(d)
	return err
}

func (s *Socket) Close() error {
	var err error
	s.closeOnce.Do(func() {
		s.queueLock.Lock()
		s.closed = true
		s.queue = nil
		s.pending = 0
		s.queueLock.Unlock()
		err = s.conn.Close()
	})
	return err
}

// ReadUntilClosed reads (and discards) everything the client sends until the connection breaks, then closes the
// socket. Reading is what processes close frames and pings, so a client that goes away is noticed right away
// instead of on the next failed write.
func (s *Socket) ReadUntilClosed() {
	defer func() { _ = s.Close() }()
	for {
		if _, _, err := s.conn.NextReader(); err != nil {
			return
		}
	}
}

func (s *Socket) isClosed() bool {
	s.queueLock.Lock()
	defer s.queueLock.Unlock()
	return s.closed
}

func (s *Socket) writeFrame(data []byte) error {
	s.locker.Lock()
	defer s.locker.Unlock()
	_ = s.conn.SetWriteDeadline(time.Now().Add(socketWriteTimeout))
	return s.conn.WriteMessage(websocket.TextMessage, data)
}

func (s *Socket) fail(err error) {
	if !s.isClosed() {
		logging.Debug.Printf("websocket encountered error, dropping (%s)", err.Error())
	}
	_ = s.Close()
}

// enqueue queues data for the writer goroutine, starting it if needed. It returns false if the socket is closed
// (or was closed now because the client cannot keep up) and should be dropped. data must not be modified after.
func (s *Socket) enqueue(data []byte) bool {
	s.queueLock.Lock()
	if s.closed {
		s.queueLock.Unlock()
		return false
	}
	if s.pending+len(data) > socketMaxPending {
		s.queueLock.Unlock()
		s.fail(errors.New("client is not reading fast enough"))
		return false
	}
	s.queue = append(s.queue, data)
	s.pending += len(data)
	start := !s.writing
	s.writing = true
	s.queueLock.Unlock()

	if start {
		go s.drain()
	}
	return true
}

// drain writes queued messages in order until the queue is empty. Only one drain runs per socket at a time.
func (s *Socket) drain() {
	for {
		s.queueLock.Lock()
		if s.closed || len(s.queue) == 0 {
			s.writing = false
			s.queueLock.Unlock()
			return
		}
		batch := s.queue
		s.queue = nil
		s.queueLock.Unlock()

		written := 0
		for _, data := range batch {
			if err := s.writeFrame(data); err != nil {
				s.fail(err)
				s.queueLock.Lock()
				s.writing = false
				s.queueLock.Unlock()
				return
			}
			written += len(data)
		}

		s.queueLock.Lock()
		s.pending -= written
		s.queueLock.Unlock()
	}
}
