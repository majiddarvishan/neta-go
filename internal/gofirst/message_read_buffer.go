package gofirst

import (
	"bufio"
	"net"
	"time"
)

const messageReadBufferSize = 4096

type messageReadSource struct {
	conn     net.Conn
	received time.Time
}

func (s *messageReadSource) Read(p []byte) (int, error) {
	n, err := s.conn.Read(p)
	if n > 0 {
		s.received = time.Now()
	}
	return n, err
}

// Only the reader goroutine owns this buffer; application payloads are copied
// out before dispatch and no connection handle retains the read-ahead storage.
type messageReadConn struct {
	net.Conn
	source messageReadSource
	reader *bufio.Reader
}

func newMessageReadConn(conn net.Conn) *messageReadConn {
	c := &messageReadConn{Conn: conn, source: messageReadSource{conn: conn}}
	c.reader = bufio.NewReaderSize(&c.source, messageReadBufferSize)
	return c
}

func (c *messageReadConn) Read(p []byte) (int, error) {
	return c.reader.Read(p)
}

// Read and ReadFull refill only an empty buffer, so every unread buffered byte
// belongs to the last underlying Read. Its arrival, not later consumption,
// starts assembly of a prefetched frame, including a trailing partial frame.
func (c *messageReadConn) frameStarted() time.Time {
	return c.source.received
}
