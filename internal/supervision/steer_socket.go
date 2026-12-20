package supervision

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/sha1"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"
)

const (
	steerFrameContinuation = 0x0
	steerFrameText         = 0x1
	steerFrameClose        = 0x8
	steerFramePing         = 0x9
	steerFramePong         = 0xa
	steerMaxMessageBytes   = 1 << 20
)

var errSteerProtocol = errors.New("Codex app-server protocol response could not be verified")

// The local app-server control socket carries WebSocket JSON-RPC. The
// connection accepts no TCP or proxy destination and sends no browser Origin.
type steerSocket struct {
	conn   net.Conn
	reader *bufio.Reader
	stop   func() bool
}

func dialSteerSocket(ctx context.Context, path string) (*steerSocket, error) {
	path = filepath.Clean(path)
	if !filepath.IsAbs(path) || strings.HasPrefix(path, `\\`) {
		return nil, errSteerProtocol
	}
	info, err := os.Lstat(path)
	if err != nil || info.Mode()&os.ModeSocket == 0 {
		return nil, errSteerProtocol
	}
	var dialer net.Dialer
	conn, err := dialer.DialContext(ctx, "unix", path)
	if err != nil {
		return nil, err
	}
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	socket, err := upgradeSteerSocket(conn)
	if err != nil {
		stop()
		_ = conn.Close()
		return nil, err
	}
	socket.stop = stop
	return socket, nil
}

func (s *steerSocket) close() {
	s.stop()
	_ = s.conn.Close()
}

func upgradeSteerSocket(conn net.Conn) (*steerSocket, error) {
	var nonce [16]byte
	rand.Read(nonce[:])
	key := base64.StdEncoding.EncodeToString(nonce[:])
	request := http.Request{
		Method: http.MethodGet,
		URL:    &url.URL{Path: "/"},
		Host:   "localhost",
		Header: http.Header{
			"Connection":            {"Upgrade"},
			"Upgrade":               {"websocket"},
			"Sec-WebSocket-Key":     {key},
			"Sec-WebSocket-Version": {"13"},
		},
	}
	if err := request.Write(conn); err != nil {
		return nil, err
	}
	limited := &io.LimitedReader{R: conn, N: 16 << 10}
	reader := bufio.NewReader(limited)
	response, err := http.ReadResponse(reader, &request)
	if err != nil {
		return nil, err
	}
	const acceptGUID = "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"
	accept := sha1.Sum([]byte(key + acceptGUID))
	if response.StatusCode != http.StatusSwitchingProtocols ||
		!strings.EqualFold(response.Header.Get("Upgrade"), "websocket") ||
		!slices.ContainsFunc(strings.Split(response.Header.Get("Connection"), ","), func(token string) bool {
			return strings.EqualFold(strings.TrimSpace(token), "upgrade")
		}) || response.Header.Get("Sec-WebSocket-Accept") != base64.StdEncoding.EncodeToString(accept[:]) ||
		response.Header.Get("Sec-WebSocket-Extensions") != "" || response.Header.Get("Sec-WebSocket-Protocol") != "" {
		return nil, errSteerProtocol
	}
	// Preserve any frame bytes buffered with the response. Frames have their
	// own limits, so the HTTP header cap is no longer needed after the upgrade.
	limited.N = 1 << 62
	return &steerSocket{conn: conn, reader: reader}, nil
}

func (s *steerSocket) sendJSON(value any) error {
	message, err := json.Marshal(value)
	if err != nil {
		return err
	}
	return s.writeFrame(steerFrameText, message)
}

func (s *steerSocket) writeFrame(opcode byte, data []byte) error {
	frame := make([]byte, 0, 14+len(data))
	frame = append(frame, 0x80|opcode)
	length := len(data)
	switch {
	case length <= 125:
		frame = append(frame, 0x80|byte(length))
	case length <= 65535:
		frame = binary.BigEndian.AppendUint16(append(frame, 0x80|126), uint16(length))
	default:
		frame = binary.BigEndian.AppendUint64(append(frame, 0x80|127), uint64(length))
	}
	var mask [4]byte
	rand.Read(mask[:])
	frame = append(frame, mask[:]...)
	for i, value := range data {
		frame = append(frame, value^mask[i%len(mask)])
	}
	n, err := s.conn.Write(frame)
	if err == nil && n != len(frame) {
		err = io.ErrShortWrite
	}
	return err
}

func (s *steerSocket) readMessage() ([]byte, error) {
	var message []byte
	fragmented := false
	for range 128 {
		opcode, final, data, err := s.readFrame()
		if err != nil {
			return nil, err
		}
		switch opcode {
		case steerFrameClose:
			return nil, io.EOF
		case steerFramePing:
			if err := s.writeFrame(steerFramePong, data); err != nil {
				return nil, err
			}
			continue
		case steerFramePong:
			continue
		case steerFrameText:
			if fragmented {
				return nil, errSteerProtocol
			}
			message = data
		case steerFrameContinuation:
			if !fragmented || len(data) > steerMaxMessageBytes-len(message) {
				return nil, errSteerProtocol
			}
			message = append(message, data...)
		default:
			return nil, errSteerProtocol
		}
		if final {
			if !utf8.Valid(message) {
				return nil, errSteerProtocol
			}
			return message, nil
		}
		fragmented = true
	}
	return nil, errSteerProtocol
}

func (s *steerSocket) readFrame() (opcode byte, final bool, data []byte, err error) {
	var head [8]byte
	if _, err = io.ReadFull(s.reader, head[:2]); err != nil {
		return 0, false, nil, err
	}
	opcode, final = head[0]&0x0f, head[0]&0x80 != 0
	size := uint64(head[1] & 0x7f)
	if head[0]&0x70 != 0 || head[1]&0x80 != 0 || opcode >= 8 && (!final || size > 125) {
		return 0, false, nil, errSteerProtocol
	}
	switch size {
	case 126:
		if _, err = io.ReadFull(s.reader, head[:2]); err != nil {
			return 0, false, nil, err
		}
		size = uint64(binary.BigEndian.Uint16(head[:2]))
	case 127:
		if _, err = io.ReadFull(s.reader, head[:]); err != nil {
			return 0, false, nil, err
		}
		size = binary.BigEndian.Uint64(head[:])
	}
	if size > steerMaxMessageBytes {
		return 0, false, nil, errSteerProtocol
	}
	data = make([]byte, int(size))
	_, err = io.ReadFull(s.reader, data)
	return opcode, final, data, err
}
