package main

import (
	"bufio"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"sync"
)

// O app (Windows) e o ajudante (Ubuntu) conversam por stdin/stdout do wsl.exe.
// Cada quadro: tamanho (4 bytes), tipo (1), sessão (4) e conteúdo.
const (
	frameRequest   byte = iota // pedido do app para o ajudante
	frameResponse              // resposta do ajudante
	frameEvent                 // aviso do ajudante (sessão fechou, mudou de pasta...)
	frameData                  // bytes do terminal, nos dois sentidos
	frameToolCall              // pedido do Claude (MCP) para o app
	frameToolReply             // resposta do app ao Claude
)

const maxFrame = 8 << 20

type frame struct {
	kind    byte
	session uint32
	payload []byte
}

type frameWriter struct {
	mu sync.Mutex
	w  io.Writer
}

func (fw *frameWriter) write(kind byte, session uint32, payload []byte) error {
	buf := make([]byte, 9+len(payload))
	binary.LittleEndian.PutUint32(buf, uint32(len(payload)))
	buf[4] = kind
	binary.LittleEndian.PutUint32(buf[5:], session)
	copy(buf[9:], payload)
	fw.mu.Lock()
	defer fw.mu.Unlock()
	_, err := fw.w.Write(buf)
	return err
}

func (fw *frameWriter) writeJSON(kind byte, session uint32, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return fw.write(kind, session, b)
}

func readFrame(r *bufio.Reader) (frame, error) {
	var head [9]byte
	if _, err := io.ReadFull(r, head[:]); err != nil {
		return frame{}, err
	}
	n := binary.LittleEndian.Uint32(head[:])
	if n > maxFrame {
		return frame{}, errors.New("quadro grande demais")
	}
	f := frame{kind: head[4], session: binary.LittleEndian.Uint32(head[5:]), payload: make([]byte, n)}
	_, err := io.ReadFull(r, f.payload)
	return f, err
}

type request struct {
	ID   uint64          `json:"id"`
	Op   string          `json:"op"`
	Args json.RawMessage `json:"args,omitempty"`
}

type response struct {
	ID    uint64          `json:"id"`
	Data  json.RawMessage `json:"data,omitempty"`
	Error string          `json:"error,omitempty"`
}

type toolCall struct {
	ID      uint64          `json:"id"`
	Tool    string          `json:"tool"`
	Args    json.RawMessage `json:"args"`
	Session uint32          `json:"session"` // aba de onde o Claude chamou; 0 se for de fora
}

// Estado de uma sessão, informado pelo ajudante.
type sessionState struct {
	ID     uint32 `json:"id"`
	Cwd    string `json:"cwd"`
	Busy   bool   `json:"busy"`
	Exit   int    `json:"exit"`
	Claude bool   `json:"claude"`
}

type openArgs struct {
	ID      uint32 `json:"id"`
	Cwd     string `json:"cwd"`
	Command string `json:"command"`
	Cols    uint16 `json:"cols"`
	Rows    uint16 `json:"rows"`
}

type runResult struct {
	Out  string `json:"out"`
	Code int    `json:"code"`
}

func mustJSON(v any) json.RawMessage {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return b
}
