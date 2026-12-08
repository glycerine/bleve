package analysis

import (
	"encoding/binary"
	"math/bits"
)

// The blocks of term locations zap's block-packed segments keep (its
// VersionBlockLocs, block_locs.go there, whose AppendLocBlock this is):
// a block is uvarint(c<<1 | packed), then c locations. Unpacked, they
// are zigzag uvarints of each one's position and start less the previous
// location's and its length less the previous length. Packed, the start
// of a location is predicted from its position step times w/4, w being
// the block's median of 4*start step / position step; zigzag(w),
// zigzag(min position step), zigzag(min start residual), zigzag(min
// length), uvarint(widths: position | start<<7 | length<<14), then for
// each location the three, less their minimums, in that many bits,
// little-endian, padded to a byte.

// BlockLocs is the locations of a full block.
const BlockLocs = 32

func zigzag(v int64) uint64   { return uint64(v<<1) ^ uint64(v>>63) }
func unzigzag(u uint64) int64 { return int64(u>>1) ^ -int64(u&1) }

// AppendLocBlock appends a block of len(dp) locations: their position and
// start steps and lengths, prevLen being the length of the location
// before them; packed or not.
func AppendLocBlock(buf []byte, dp, ds, ln []int64, prevLen int64, packed bool) []byte {
	c := len(dp)
	h := uint64(c) << 1
	if packed && c > 0 {
		h |= 1
	}
	buf = binary.AppendUvarint(buf, h)
	if c == 0 {
		return buf
	}
	if h&1 == 0 {
		pl := prevLen
		for i := range dp {
			buf = binary.AppendUvarint(buf, zigzag(dp[i]))
			buf = binary.AppendUvarint(buf, zigzag(ds[i]))
			buf = binary.AppendUvarint(buf, zigzag(ln[i]-pl))
			pl = ln[i]
		}
		return buf
	}
	wq := blockWidth(dp, ds)
	var res [BlockLocs]int64
	minP, minR, minL := dp[0], int64(0), ln[0]
	for i := range dp {
		res[i] = ds[i] - predStart(dp[i], wq)
		if i == 0 || res[i] < minR {
			minR = res[i]
		}
		minP, minL = min(minP, dp[i]), min(minL, ln[i])
	}
	var maxP, maxR, maxL uint64
	for i := range dp {
		maxP = max(maxP, uint64(dp[i]-minP))
		maxR = max(maxR, uint64(res[i]-minR))
		maxL = max(maxL, uint64(ln[i]-minL))
	}
	bp, br, bl := uint(bits.Len64(maxP)), uint(bits.Len64(maxR)), uint(bits.Len64(maxL))
	for _, v := range [4]int64{wq, minP, minR, minL} {
		buf = binary.AppendUvarint(buf, zigzag(v))
	}
	buf = binary.AppendUvarint(buf, uint64(bp)|uint64(br)<<7|uint64(bl)<<14)
	bw := bitWriter{buf: buf}
	for i := range dp {
		bw.put(uint64(dp[i]-minP), bp)
		bw.put(uint64(res[i]-minR), br)
		bw.put(uint64(ln[i]-minL), bl)
	}
	return bw.done()
}

func blockWidth(dp, ds []int64) int64 {
	var q [BlockLocs]int64
	n := 0
	for i := range dp {
		if dp[i] > 0 && ds[i] >= 0 && ds[i] < 1<<40 && dp[i] < 1<<40 {
			q[n] = (4*ds[i] + dp[i]/2) / dp[i]
			n++
		}
	}
	if n == 0 {
		return 0
	}
	for i := 1; i < n; i++ {
		for j := i; j > 0 && q[j] < q[j-1]; j-- {
			q[j], q[j-1] = q[j-1], q[j]
		}
	}
	return q[n/2]
}

func predStart(dp, w int64) int64 { return (dp * w) >> 2 }

type bitWriter struct {
	buf []byte
	acc uint64
	n   uint
}

func (b *bitWriter) put(v uint64, width uint) {
	if width == 0 {
		return
	}
	if width > 32 {
		b.put(v&0xffffffff, 32)
		b.put(v>>32, width-32)
		return
	}
	b.acc |= (v & (1<<width - 1)) << b.n
	b.n += width
	for b.n >= 8 {
		b.buf = append(b.buf, byte(b.acc))
		b.acc >>= 8
		b.n -= 8
	}
}

func (b *bitWriter) done() []byte {
	if b.n > 0 {
		b.buf = append(b.buf, byte(b.acc))
	}
	return b.buf
}

// locBlockReader reads locations PackedLocs packed (which it wrote, so
// trusts them).
type locBlockReader struct {
	b                  []byte
	p                  int
	pos, start, length int64
	acc                uint64
	n                  uint
}

func (r *locBlockReader) uv() uint64 {
	v, k := binary.Uvarint(r.b[r.p:])
	r.p += k
	return v
}

func (r *locBlockReader) zz() int64 { return unzigzag(r.uv()) }

func (r *locBlockReader) emit(fn func(pos, start, end int)) {
	fn(int(r.pos), int(r.start), int(r.start+r.length))
}

func (r *locBlockReader) first(fn func(pos, start, end int)) {
	r.pos, r.start, r.length = r.zz(), r.zz(), r.zz()
	r.emit(fn)
}

func (r *locBlockReader) bits(width uint) uint64 {
	if width == 0 {
		return 0
	}
	if width > 32 {
		lo := r.bits(32)
		return lo | r.bits(width-32)<<32
	}
	for r.n < width {
		r.acc |= uint64(r.b[r.p]) << r.n
		r.p++
		r.n += 8
	}
	v := r.acc & (1<<width - 1)
	r.acc >>= width
	r.n -= width
	return v
}

func (r *locBlockReader) block(c int, packed bool, fn func(pos, start, end int)) {
	if !packed {
		for range c {
			r.pos += r.zz()
			r.start += r.zz()
			r.length += r.zz()
			r.emit(fn)
		}
		return
	}
	wq, minP, minR, minL := r.zz(), r.zz(), r.zz(), r.zz()
	widths := r.uv()
	bp, br, bl := uint(widths&127), uint(widths>>7&127), uint(widths>>14&127)
	r.acc, r.n = 0, 0
	for range c {
		dp := int64(r.bits(bp)) + minP
		r.pos += dp
		r.start += int64(r.bits(br)) + minR + predStart(dp, wq)
		r.length = int64(r.bits(bl)) + minL
		r.emit(fn)
	}
	r.acc, r.n = 0, 0
}
