package gparity

import (
	"math/rand"
	"testing"
)

// encSigned 把有符号值编码成记录里的 uint32 小端负载。
func encSigned(v int32) uint32 { return uint32(v) }

func extraCorpus(seed int64, n int) []byte {
	rnd := rand.New(rand.NewSource(seed))
	out := []byte{}
	for i := 0; i < n; i++ {
		k := rnd.Intn(10) + 1
		vals := make([]uint32, k)
		for j := range vals {
			vals[j] = encSigned(int32(rnd.Intn(2001) - 1000))
		}
		out = append(out, rec(rnd.Intn(3)+1, vals)...)
	}
	return out
}

func extraSplits(t *testing.T, data []byte, chunk int) {
	a, ea := runAll(data, len(data))
	limit := chunk
	if limit <= 0 {
		limit = 1
	}
	for c := 1; c <= limit; c++ {
		b, eb := runAll(data, c)
		if !eq(a, b) || !eqE(ea, eb) {
			t.Fatalf("chunk %d mismatch: results %d/%d errs %v/%v", c, len(a), len(b), ea, eb)
		}
	}
}

func TestExtraNegativeOdds(t *testing.T) {
	data := extraCorpus(99, 64)
	if len(data) == 0 {
		t.Fatal("empty")
	}
	extraSplits(t, data, 17)
	// 手工核对：-3 是奇数，-4 与 -2 是偶数。
	got, errs := runAll(rec(1, []uint32{encSigned(-3), encSigned(-4), encSigned(-2), encSigned(5)}), 64)
	if len(errs) != 0 || len(got) != 1 || got[0] != 2 {
		t.Fatalf("negative parity mismatch: %v %v", got, errs)
	}
}

func TestExtraHugeCountResync(t *testing.T) {
	// 版本 2 的头可表示 2000 个元素（> MaxCount）。构造完整记录：
	// 头部 + 2000*4 字节负载，随后接两条正常记录。
	tooLong := hdr(2, 2000)
	for i := 0; i < 2000; i++ {
		tooLong = append(tooLong, byte(i), byte(i>>8), 0, 0)
	}
	data := append([]byte{}, tooLong...)
	data = append(data, rec(2, []uint32{1, 2})...)
	data = append(data, rec(3, []uint32{3})...)
	got, errs := runAll(data, 1)
	if !eqE(errs, []ErrCode{ErrTooLong}) {
		t.Fatalf("errs = %v", errs)
	}
	// 超长记录的负载全部被丢弃后，后续两记录应继续解析。
	if len(got) != 2 || got[0] != 1 || got[1] != 1 {
		t.Fatalf("resync results = %v", got)
	}
}

func TestExtraBadChecksumResync(t *testing.T) {
	bad := rec(3, []uint32{7, 8})
	bad[len(bad)-1] ^= 0xFF
	data := append(bad, rec(2, []uint32{1, 2, 3})...)
	got, errs := runAll(data, 1)
	if !eqE(errs, []ErrCode{ErrChecksum}) {
		t.Fatalf("errs = %v", errs)
	}
	if len(got) != 1 || got[0] != 2 {
		t.Fatalf("got = %v", got)
	}
}

func TestExtraMaxCountBoundary(t *testing.T) {
	vals := make([]uint32, MaxCount)
	for i := range vals {
		vals[i] = uint32(i)
	}
	if _, errs := runAll(rec(3, vals), 7); len(errs) != 0 {
		t.Fatalf("MaxCount should be accepted: %v", errs)
	}
	for _, ver := range []int{2, 3} {
		too := make([]uint32, MaxCount+1)
		if _, errs := runAll(rec(ver, too), 1); !eqE(errs, []ErrCode{ErrTooLong}) {
			t.Fatalf("v%d MaxCount+1 should be rejected: %v", ver, errs)
		}
	}
}

func TestExtraMidChecksumTrunc(t *testing.T) {
	r := rec(3, []uint32{1, 2})
	if _, errs := runAll(r[:len(r)-1], 3); !eqE(errs, []ErrCode{ErrTrunc}) {
		t.Fatalf("errs = %v", errs)
	}
}
