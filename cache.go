package pufferpanel

import (
	"github.com/pufferpanel/pufferpanel/v3/config"
	"sync"
	"time"
)

type cacheMessage struct {
	msg  []byte
	time int64
}

type MemoryCache struct {
	Buffer   []cacheMessage
	Capacity int
	Size     int
	Lock     sync.RWMutex
}

func CreateCache() *MemoryCache {
	capacity := config.ConsoleBuffer.Value()
	if capacity <= 0 {
		capacity = 50
	}
	return &MemoryCache{
		Buffer:   make([]cacheMessage, 0),
		Capacity: capacity * 1024, //convert to KB
	}
}

func (c *MemoryCache) Read() (msg []byte, lastTime int64) {
	msg, lastTime = c.ReadFrom(0)
	return
}

func (c *MemoryCache) ReadFrom(startTime int64) (msg []byte, lastTime int64) {
	c.Lock.RLock()
	defer c.Lock.RUnlock()

	lastTime = time.Now().UnixMicro()

	//size the result once instead of growing it message by message
	size := 0
	for _, v := range c.Buffer {
		if v.time > startTime {
			size += len(v.msg)
		}
	}

	msg = make([]byte, 0, size)
	for _, v := range c.Buffer {
		if v.time > startTime {
			msg = append(msg, v.msg...)
		}
	}

	return
}

func (c *MemoryCache) Write(b []byte) (n int, err error) {
	c.Lock.Lock()
	defer c.Lock.Unlock()
	n = len(b)

	//a single write larger than the whole buffer only keeps its end (this used to panic)
	if c.Capacity > 0 && len(b) > c.Capacity {
		b = b[len(b)-c.Capacity:]
	}

	//remove data until we've gotten small enough
	drop := 0
	for drop < len(c.Buffer) && c.Size+len(b) > c.Capacity {
		c.Size = c.Size - len(c.Buffer[drop].msg)
		c.Buffer[drop] = cacheMessage{} //release the dropped message
		drop++
	}
	c.Buffer = c.Buffer[drop:]

	co := make([]byte, len(b))
	copy(co, b)

	c.Buffer = append(c.Buffer, cacheMessage{msg: co, time: time.Now().UnixMicro()})
	c.Size = c.Size + len(co)
	return
}
