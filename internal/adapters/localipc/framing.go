// Package localipc implements the separately authenticated, host-only local channel.
package localipc

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"unicode/utf8"
)

const MaxFrameBytes = 2 * 1024 * 1024

var ErrFrameSize = errors.New("SIZE_LIMIT: invalid IPC frame length")

func ReadFrame(r io.Reader) (json.RawMessage, error) {
	var header [4]byte
	if _, err := io.ReadFull(r, header[:]); err != nil {
		return nil, err
	}
	n := binary.BigEndian.Uint32(header[:])
	if n == 0 || n > MaxFrameBytes {
		return nil, ErrFrameSize
	}
	data := make([]byte, n)
	if _, err := io.ReadFull(r, data); err != nil {
		return nil, err
	}
	if !utf8.Valid(data) || !json.Valid(data) {
		return nil, errors.New("INVALID_REQUEST: invalid JSON frame")
	}
	return data, nil
}

func WriteFrame(w io.Writer, value any) error {
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	if len(data) == 0 || len(data) > MaxFrameBytes {
		return ErrFrameSize
	}
	var header [4]byte
	binary.BigEndian.PutUint32(header[:], uint32(len(data)))
	for _, part := range [][]byte{header[:], data} {
		for len(part) > 0 {
			n, err := w.Write(part)
			if err != nil {
				return err
			}
			if n <= 0 {
				return io.ErrShortWrite
			}
			part = part[n:]
		}
	}
	return nil
}

type RPCError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func (e *RPCError) Error() string { return e.Code + ": " + e.Message }
func SafeError(err error) *RPCError {
	var typed *RPCError
	if errors.As(err, &typed) {
		return typed
	}
	data, _ := json.Marshal(err)
	var coded RPCError
	if json.Unmarshal(data, &coded) == nil && coded.Code != "" {
		return &coded
	}
	return &RPCError{Code: "INTERNAL_ERROR", Message: "The operation could not be completed."}
}
