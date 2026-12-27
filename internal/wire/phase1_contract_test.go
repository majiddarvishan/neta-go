package wire_test

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"strings"
	"testing"

	"github.com/majiddarvishan/neta-go/internal/wire"
)

func TestPhase1IndependentBindVectors(t *testing.T) {
	for _, version := range []int{1, 2} {
		for _, response := range []bool{false, true} {
			for _, size := range []int{0, 19, 20, 21} {
				name := strings.Repeat("x", size)
				limit := 20
				encode := wire.EncodeBindRequestV2
				decode := wire.DecodeBindRequestV2
				command := byte(0x01)
				body := append([]byte{1}, []byte(name)...)
				if version == 1 {
					limit = 19
					encode = wire.EncodeBindRequest
					decode = wire.DecodeBindRequest
					body = append(body, 0)
				}
				if response {
					command = 0x81
					if version == 1 {
						encode = func(seq uint32, bind wire.Bind) ([]byte, error) {
							return wire.EncodeBindResponse(seq, 0, bind)
						}
						decode = wire.DecodeBindResponse
					} else {
						encode = func(seq uint32, bind wire.Bind) ([]byte, error) {
							return wire.EncodeBindResponseV2(seq, 0, bind)
						}
						decode = wire.DecodeBindResponseV2
					}
				}
				want := make([]byte, 10+len(body))
				binary.BigEndian.PutUint32(want[:4], uint32(len(want)))
				want[4] = command
				copy(want[6:10], []byte{1, 2, 3, 4})
				copy(want[10:], body)
				got, err := encode(0x01020304, wire.Bind{Type: 1, SystemID: name})
				if size > limit {
					if !errors.Is(err, wire.ErrInvalidSystemID) {
						t.Fatalf("V%d command=%x size=%d encode error=%v", version, command, size, err)
					}
				} else if err != nil || !bytes.Equal(got, want) {
					t.Fatalf("V%d command=%x size=%d bytes=%x want=%x error=%v", version, command, size, got, want, err)
				}
				frame, err := wire.DecodeFrame(want)
				if err != nil {
					t.Fatal(err)
				}
				bind, err := decode(frame)
				if size > limit {
					if !errors.Is(err, wire.ErrInvalidSystemID) {
						t.Fatalf("V%d command=%x size=%d decode error=%v", version, command, size, err)
					}
				} else if err != nil || bind.Type != 1 || bind.SystemID != name {
					t.Fatalf("V%d command=%x size=%d decoded=%+v error=%v", version, command, size, bind, err)
				}
			}
		}
	}
}

func TestPhase1BindNULAndDirection(t *testing.T) {
	for _, tc := range []struct {
		name string
		body []byte
		v1   bool
		v2   bool
	}{
		{"uni-v1", []byte{0, 'x', 0}, true, false},
		{"bi-v1", []byte{1, 'x', 0}, true, false},
		{"uni-v2", []byte{0, 'x'}, false, true},
		{"bi-v2", []byte{1, 'x'}, false, true},
		{"embedded-nul", []byte{1, 'a', 0, 'b', 0}, false, false},
		{"invalid-direction", []byte{2, 'x', 0}, false, false},
		{"empty", nil, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			frame := wire.Frame{Header: wire.Header{Command: 1}, Body: tc.body}
			_, err1 := wire.DecodeBindRequest(frame)
			_, err2 := wire.DecodeBindRequestV2(frame)
			if (err1 == nil) != tc.v1 || (err2 == nil) != tc.v2 {
				t.Fatalf("V1=%v V2=%v; want valid=%v/%v", err1, err2, tc.v1, tc.v2)
			}
		})
	}
	for _, encode := range []func(uint32, wire.Bind) ([]byte, error){
		wire.EncodeBindRequest, wire.EncodeBindRequestV2,
		func(seq uint32, bind wire.Bind) ([]byte, error) { return wire.EncodeBindResponse(seq, 0, bind) },
		func(seq uint32, bind wire.Bind) ([]byte, error) { return wire.EncodeBindResponseV2(seq, 0, bind) },
	} {
		for _, bind := range []wire.Bind{{Type: 2, SystemID: "x"}, {Type: 1, SystemID: "a\x00b"}} {
			if _, err := encode(1, bind); err == nil {
				t.Fatalf("invalid Bind accepted: %+v", bind)
			}
		}
	}
}

func TestPhase1IndependentControlVectors(t *testing.T) {
	for _, tc := range []struct {
		encode func(uint32) ([]byte, error)
		hex    string
	}{
		{wire.EncodeUnbindRequest, "0000000a0300ffffffff"},
		{wire.EncodeUnbindResponse, "0000000a8300ffffffff"},
		{wire.EncodeEnquireLinkRequest, "0000000a0400ffffffff"},
		{wire.EncodeEnquireLinkResponse, "0000000a8400ffffffff"},
	} {
		want, err := hex.DecodeString(tc.hex)
		if err != nil {
			t.Fatal(err)
		}
		got, err := tc.encode(^uint32(0))
		if err != nil || !bytes.Equal(got, want) {
			t.Fatalf("got=%x want=%x error=%v", got, want, err)
		}
		if _, err := wire.DecodeFrame(want); err != nil {
			t.Fatal(err)
		}
		want[3] = 11
		if _, err := wire.DecodeFrame(append(want, 0)); !errors.Is(err, wire.ErrInvalidControlBody) {
			t.Fatalf("control body error=%v", err)
		}
	}
}

func TestPhase1IndependentLengthBoundaries(t *testing.T) {
	for _, size := range []int{0, 1, (1 << 20) - 10, (1 << 20) - 9} {
		body := bytes.Repeat([]byte{0xa5}, size)
		got, err := wire.EncodeStreamRequest(0xffffffff, body)
		if size > (1<<20)-10 {
			if !errors.Is(err, wire.ErrFrameTooLarge) {
				t.Fatalf("oversize encode error=%v", err)
			}
			continue
		}
		if err != nil || len(got) != size+10 || binary.BigEndian.Uint32(got[:4]) != uint32(size+10) ||
			got[4] != 2 || got[5] != 0 || binary.BigEndian.Uint32(got[6:10]) != 0xffffffff || !bytes.Equal(got[10:], body) {
			t.Fatalf("size=%d invalid encoded frame; error=%v", size, err)
		}
		frame, err := wire.DecodeFrame(got)
		if err != nil || !bytes.Equal(frame.Body, body) {
			t.Fatalf("size=%d decode error=%v", size, err)
		}
	}
	for _, length := range []uint32{0, 9, (1 << 20) + 1, 0xffffffff} {
		header := []byte{0, 0, 0, 0, 2, 0, 0, 0, 0, 1}
		binary.BigEndian.PutUint32(header[:4], length)
		if _, err := wire.ParseHeader(header); err == nil {
			t.Fatalf("invalid length=%d accepted", length)
		}
	}
}
