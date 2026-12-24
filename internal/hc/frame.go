package hc

import (
	"encoding/binary"
	"errors"
)

// 프레임 종류. hc schema/README.md의 프레임 모드 정의를 따른다.
const (
	KindData           byte = 0
	KindCredit         byte = 1
	KindClose          byte = 2
	KindResize         byte = 3
	KindFocus          byte = 4
	KindFacts          byte = 5
	KindAutomaticInput byte = 6
	KindSizeControl    byte = 7
)

const (
	headerLen  = 9
	maxPayload = 16 << 20 // hc가 정한 프레임 내용 최대 크기
	rpcChannel = 0
)

// Frame은 [channel u32 LE][kind u8][len u32 LE][payload] 한 덩어리다.
type Frame struct {
	Channel uint32
	Kind    byte
	Payload []byte
}

var errTooLarge = errors.New("hc: frame payload too large")

// Encode는 프레임을 바이트로 만든다.
func (f Frame) Encode() []byte {
	b := make([]byte, headerLen+len(f.Payload))
	binary.LittleEndian.PutUint32(b[0:4], f.Channel)
	b[4] = f.Kind
	binary.LittleEndian.PutUint32(b[5:9], uint32(len(f.Payload)))
	copy(b[headerLen:], f.Payload)
	return b
}

// FrameReader는 쪼개지거나 붙어서 온 바이트를 프레임 단위로 자른다.
type FrameReader struct{ buf []byte }

// Push는 새 바이트를 더하고, 완성된 프레임들을 돌려준다.
// 돌려준 Payload는 내부 버퍼와 공유하지 않는 복사본이다.
func (r *FrameReader) Push(chunk []byte) ([]Frame, error) {
	r.buf = append(r.buf, chunk...)
	var out []Frame
	for len(r.buf) >= headerLen {
		n := binary.LittleEndian.Uint32(r.buf[5:9])
		if n > maxPayload {
			return out, errTooLarge
		}
		if len(r.buf) < headerLen+int(n) {
			break
		}
		p := make([]byte, n)
		copy(p, r.buf[headerLen:headerLen+int(n)])
		out = append(out, Frame{Channel: binary.LittleEndian.Uint32(r.buf[0:4]), Kind: r.buf[4], Payload: p})
		r.buf = r.buf[headerLen+int(n):]
	}
	if len(r.buf) == 0 {
		r.buf = nil // 다 쓴 버퍼는 놓아준다
	}
	return out, nil
}

func uint32LE(n int) []byte {
	b := make([]byte, 4)
	binary.LittleEndian.PutUint32(b, uint32(n))
	return b
}
