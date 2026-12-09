package gparity

// MaxCount 是单条记录允许的最大元素数。
const MaxCount = 256

// ErrCode 是错误编号。
type ErrCode int

// 错误编号表。
const (
	ErrTooLong  ErrCode = 1
	ErrChecksum ErrCode = 2
	ErrVersion  ErrCode = 3
	ErrTrunc    ErrCode = 4
)

// 解析状态。Parser 逐字节推进，不缓存输入，因此任意切分都得到相同结果。
const (
	stVersion  = iota // 等待版本字节
	stCount           // 读取该版本宽度下的元素数
	stBody            // 读取元素体（每个元素 4 字节小端）
	stChecksum        // 读取版本 3 的校验字节
	stSkip            // 丢弃一条已判定超长的记录
)

// Parser 逐字节增量解析记录流。
type Parser struct {
	state uint8

	ver   byte
	width int

	cnt   uint32 // 已解码的元素数
	cbyte int    // 元素数字段已读字节数

	idx   uint32 // 元素体内已完成的元素数
	val   uint32 // 当前元素的小端累加值
	vbyte int    // 当前元素已读字节数
	odd   uint64 // 当前记录中的奇数个数
	sum   byte   // 版本 3 校验累加值

	skip uint64 // 超长记录剩余待丢弃字节数

	errs []ErrCode
}

func width(ver byte) (int, bool) {
	switch ver {
	case 1:
		return 1, true
	case 2:
		return 2, true
	case 3:
		return 4, true
	}
	return 0, false
}

// New 构造解析器。
func New() *Parser {
	return &Parser{}
}

// Feed 喂入一段字节，返回本次解出的结果。
// 每个完整且合法的记录返回一个 float64（该记录中奇数元素的个数）。
func (p *Parser) Feed(chunk []byte) ([]float64, error) {
	var out []float64
	for _, b := range chunk {
		switch p.state {
		case stVersion:
			if w, ok := width(b); ok {
				p.ver = b
				p.width = w
				p.cnt = 0
				p.cbyte = 0
				p.state = stCount
			} else {
				// 版本未知，其头部宽度也无从得知：只消费版本字节，
				// 就地重新同步，后续记录继续解析。
				p.errs = append(p.errs, ErrVersion)
			}

		case stCount:
			p.cnt = p.cnt<<8 | uint32(b)
			p.cbyte++
			if p.cbyte < p.width {
				continue
			}
			p.odd = 0
			p.sum = 0
			p.idx = 0
			p.val = 0
			p.vbyte = 0
			switch {
			case p.cnt > MaxCount:
				// 记录长度可由计数推得，按字节丢弃，保留 O(1) 内存，
				// 并且不影响后续记录的解析。
				p.errs = append(p.errs, ErrTooLong)
				p.skip = uint64(p.cnt) * 4
				if p.ver == 3 {
					p.skip++ // 连同校验字节一起丢弃
				}
				p.state = stSkip
			case p.cnt == 0:
				if p.ver == 3 {
					p.state = stChecksum
				} else {
					out = append(out, 0)
					p.state = stVersion
				}
			default:
				p.state = stBody
			}

		case stBody:
			p.val |= uint32(b) << (8 * p.vbyte)
			p.sum += b
			p.vbyte++
			if p.vbyte < 4 {
				continue
			}
			// 用最低位判断奇偶：这等价于对补码表示的负值求奇偶，
			// 不会把负的奇数误判为偶数。
			if p.val&1 == 1 {
				p.odd++
			}
			p.idx++
			p.val = 0
			p.vbyte = 0
			if p.idx < p.cnt {
				continue
			}
			if p.ver == 3 {
				p.state = stChecksum
			} else {
				out = append(out, float64(p.odd))
				p.state = stVersion
			}

		case stChecksum:
			if p.sum == b {
				out = append(out, float64(p.odd))
			} else {
				p.errs = append(p.errs, ErrChecksum)
			}
			p.state = stVersion

		case stSkip:
			p.skip--
			if p.skip == 0 {
				p.state = stVersion
			}
		}
	}
	return out, nil
}

// Close 结束解析并给出截断错误。
func (p *Parser) Close() error {
	switch p.state {
	case stCount, stBody, stChecksum:
		p.errs = append(p.errs, ErrTrunc)
		p.state = stVersion
	}
	// stSkip 对应的记录已经上报过 ErrTooLong，不再重复报截断。
	return nil
}

// Errors 返回错误编号序列。
func (p *Parser) Errors() []ErrCode {
	return p.errs
}
