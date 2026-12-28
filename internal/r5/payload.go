package r5

import (
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"hash/crc32"
)

var errPayload = errors.New("invalid R5 payload")

type Identity struct {
	ID        uint64
	Session   uint32
	Phase     uint8
	Direction uint8
	PlanNS    int64
}

func (g *Generator) Token() [16]byte { return g.token }

func RunToken(runID string) [16]byte {
	sum := sha256.Sum256([]byte(runID))
	return [16]byte(sum[:16])
}

func EncodePayload(token [16]byte, id Identity) [PayloadSize]byte {
	var p [PayloadSize]byte
	copy(p[:8], "NETAR5P1")
	copy(p[8:24], token[:])
	binary.LittleEndian.PutUint64(p[24:32], id.ID)
	binary.LittleEndian.PutUint32(p[32:36], id.Session)
	p[36], p[37] = id.Phase, id.Direction
	binary.LittleEndian.PutUint64(p[40:48], uint64(id.PlanNS))
	binary.LittleEndian.PutUint32(p[48:52], crc32.ChecksumIEEE(p[:48]))
	for i := 52; i < len(p); i++ {
		p[i] = byte(uint64(i) + id.ID + uint64(id.Session)*17 + uint64(id.Phase)*31 + uint64(id.Direction)*47)
	}
	return p
}

func DecodePayload(token [16]byte, p []byte, sessions int) (Identity, error) {
	if len(p) != PayloadSize || string(p[:8]) != "NETAR5P1" || string(p[8:24]) != string(token[:]) {
		return Identity{}, errPayload
	}
	id := Identity{ID: binary.LittleEndian.Uint64(p[24:32]), Session: binary.LittleEndian.Uint32(p[32:36]), Phase: p[36], Direction: p[37], PlanNS: int64(binary.LittleEndian.Uint64(p[40:48]))}
	if sessions < 1 || uint64(id.Session) >= uint64(sessions) || uint32(id.ID%uint64(sessions)) != id.Session || (id.Phase != 1 && id.Phase != 2) || id.Direction > 1 || id.PlanNS < 0 {
		return id, errPayload
	}
	expected := EncodePayload(token, id)
	for i := range expected {
		if p[i] != expected[i] {
			return id, errPayload
		}
	}
	return id, nil
}
