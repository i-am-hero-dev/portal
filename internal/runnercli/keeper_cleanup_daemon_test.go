package runnercli

import (
	"bufio"
	"crypto/sha1" //nolint:gosec // the WebSocket handshake asks for it
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"io"
	"net/http"
)

// fakeThreadServer is an app-server that knows one thread with this status. With
// "unanswered" it refuses the connection.
func fakeThreadServer(status string) http.HandlerFunc {
	return fakeAppServer(status == "unanswered", func(method string) (string, []string) {
		if method == "thread/resume" {
			return `{"thread":{"id":"thread-1","status":{"type":"` + status + `"}}}`, nil
		}
		return `{}`, nil
	})
}

// fakeAppServer answers each request with the result of answer, then sends its notices.
func fakeAppServer(refuse bool, answer func(method string) (string, []string)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		hijacker, ok := w.(http.Hijacker)
		if refuse || !ok {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		conn, buf, err := hijacker.Hijack()
		if err != nil {
			return
		}
		defer conn.Close()
		sum := sha1.Sum([]byte(r.Header.Get("Sec-WebSocket-Key") + "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"))                                                                                         //nolint:gosec // see above
		_, _ = io.WriteString(conn, "HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Accept: "+base64.StdEncoding.EncodeToString(sum[:])+"\r\n\r\n") //nolint:errcheck // the client sees it
		for {
			var req struct {
				ID     json.RawMessage `json:"id"`
				Method string          `json:"method"`
			}
			if json.Unmarshal(readFrame(buf.Reader), &req) != nil {
				return
			}
			result, notices := answer(req.Method)
			if len(req.ID) > 0 {
				writeFrame(conn, []byte(`{"id":`+string(req.ID)+`,"result":`+result+`}`))
			}
			for _, notice := range notices {
				writeFrame(conn, []byte(notice))
			}
		}
	}
}

// readFrame reads one short masked text frame, nil at the end.
func readFrame(r *bufio.Reader) []byte {
	var head [2]byte
	if _, err := io.ReadFull(r, head[:]); err != nil {
		return nil
	}
	size := int(head[1] & 127)
	if size == 126 {
		var n uint16
		if binary.Read(r, binary.BigEndian, &n) != nil {
			return nil
		}
		size = int(n)
	}
	body := make([]byte, 4+size)
	if _, err := io.ReadFull(r, body); err != nil {
		return nil
	}
	for i := range body[4:] {
		body[4+i] ^= body[i%4]
	}
	return body[4:]
}

// writeFrame writes a text frame shorter than 126 bytes.
func writeFrame(w io.Writer, data []byte) {
	_, _ = w.Write(append([]byte{0x81, byte(len(data))}, data...)) //nolint:errcheck // the client sees it
}
