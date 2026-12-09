// Tabghostty: binary output frames (openspec/changes/phase6-daemon-ghostty-screen design D3,
// spec bundled-daemon "Binary output frames format"), and the terminal snapshot frames of
// snapshot attach (openspec/changes/snapshot-attach design D3, spec bundled-daemon "Snapshot
// attach"). Not part of upstream webtabinal; see daemon/UPSTREAM.md for the matching changes in
// ws.go.
//
// A client that attaches a session with {"t":"attach","sid":…,"binary":true} receives that
// session's replay or terminal snapshot, and its output, as binary WebSocket messages:
//
//	byte 0      kind (below)
//	byte 1      sid length N (1–255)
//	byte 2..2+N sid (ASCII)
//	rest        payload
//
//	kind  meaning                                 payload
//	0x01  output                                  raw PTY bytes
//	0x02  replay chunk, more follow               raw PTY bytes
//	0x03  final replay chunk                      raw PTY bytes
//	0x04  terminal snapshot chunk, more follow    the next piece of the snapshot
//	0x05  final terminal snapshot chunk           the last piece of the snapshot
//
// Replay and snapshot payloads are at most 1 MiB each. The 0x04 payloads followed by the 0x05
// payload, joined in order, are exactly the libghostty-vt terminal snapshot; a snapshot is sent
// only when the same attach also carried "snapshot" with the daemon's libghostty-vt version
// (ws.go). Every other frame stays JSON. Binary frames share the client's send queue with JSON
// frames; writeClient tells them apart by the first byte, because json.Marshal output never
// starts with a byte in 0x01–0x05.

package server

import (
	"time"

	"github.com/gorilla/websocket"
)

const (
	binaryKindOutput     byte = 0x01
	binaryKindReplay     byte = 0x02
	binaryKindReplayDone byte = 0x03
	// Tabghostty: snapshot-attach design D3.
	binaryKindSnapshot     byte = 0x04
	binaryKindSnapshotDone byte = 0x05
)

// binaryReplayChunk is the replay chunk size for binary frames. They carry raw bytes (no
// base64) and Tabghostty accepts messages up to 16 MiB, so a full 5 MiB ring is 5 frames
// instead of the 214 that the JSON path's 24 KiB chunks need.
const binaryReplayChunk = 1 << 20

// binarySnapshotChunk is the largest terminal snapshot payload per message.
const binarySnapshotChunk = 1 << 20

// binarySID reports whether sid fits the binary frame header (ASCII, 1–255 bytes).
func binarySID(sid string) bool {
	if len(sid) == 0 || len(sid) > 0xFF {
		return false
	}
	for i := 0; i < len(sid); i++ {
		if sid[i] >= 0x80 {
			return false
		}
	}
	return true
}

// binaryFrame encodes one binary message. sid must satisfy binarySID.
func binaryFrame(kind byte, sid string, data []byte) []byte {
	b := make([]byte, 0, 2+len(sid)+len(data))
	b = append(b, kind, byte(len(sid)))
	b = append(b, sid...)
	return append(b, data...)
}

// wsMessageType picks the WebSocket message type for a queued frame: binary for a first byte
// in 0x01–0x05, text (JSON) otherwise.
func wsMessageType(b []byte) int {
	if len(b) > 0 && b[0] >= binaryKindOutput && b[0] <= binaryKindSnapshotDone {
		return websocket.BinaryMessage
	}
	return websocket.TextMessage
}

// setBinaryLocked records whether the latest attach of sid on this connection asked for
// binary frames. c.mu must be held.
func (c *wsClient) setBinaryLocked(sid string, binary bool) {
	if c.binary == nil {
		c.binary = map[string]bool{}
	}
	c.binary[sid] = binary && binarySID(sid)
}

// usesBinary reports whether sid's replay and output go to this client as binary frames.
func (c *wsClient) usesBinary(sid string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.binary[sid]
}

// sendReplayBinary sends the ring contents as 0x02 chunks ending with a 0x03 chunk.
// An empty ring is a single empty 0x03 message.
//
// It runs on the client's read goroutine (attach) and waits for room in the send queue
// before each chunk (waitForSendRoom). Tabghostty attaches every session back to back on
// launch and on each reconnect, and without the wait the replays of a few full rings
// overflow the queue, which disconnects the client.
func (h *Hub) sendReplayBinary(c *wsClient, sid string, buf []byte, chunk int) {
	if len(buf) == 0 {
		h.sendBytes(c, binaryFrame(binaryKindReplayDone, sid, nil))
		return
	}
	for i := 0; i < len(buf); i += chunk {
		end := i + chunk
		if end > len(buf) {
			end = len(buf)
		}
		kind := binaryKindReplay
		if end >= len(buf) {
			kind = binaryKindReplayDone
		}
		if !waitForSendRoom(c) {
			return
		}
		h.sendBytes(c, binaryFrame(kind, sid, buf[i:end]))
	}
}

// waitForSendRoom blocks until c's send queue is at most half full, leaving the other half
// for frames that other goroutines enqueue without waiting (output, state, sessions). Only
// the client's own read goroutine may call it. It returns false once c is disconnected;
// writeClient disconnects a client that stops reading when its write deadline passes.
func waitForSendRoom(c *wsClient) bool {
	for len(c.send) > cap(c.send)/2 {
		select {
		case <-c.quit:
			return false
		case <-time.After(time.Millisecond):
		}
	}
	return true
}

// sendSnapshotBinary sends a terminal snapshot as 0x04 chunks ending with a 0x05 chunk; a
// snapshot of at most binarySnapshotChunk bytes is a single 0x05 message. Like
// sendReplayBinary, it runs on the client's read goroutine and waits for room in the send
// queue before each chunk.
func (h *Hub) sendSnapshotBinary(c *wsClient, sid string, snap []byte) {
	for i := 0; i < len(snap); i += binarySnapshotChunk {
		end := i + binarySnapshotChunk
		if end > len(snap) {
			end = len(snap)
		}
		kind := binaryKindSnapshot
		if end >= len(snap) {
			kind = binaryKindSnapshotDone
		}
		if !waitForSendRoom(c) {
			return
		}
		h.sendBytes(c, binaryFrame(kind, sid, snap[i:end]))
	}
}

// sendOutputBinary sends live output as a 0x01 message.
func (h *Hub) sendOutputBinary(c *wsClient, sid string, data []byte) {
	h.sendBytes(c, binaryFrame(binaryKindOutput, sid, data))
}
