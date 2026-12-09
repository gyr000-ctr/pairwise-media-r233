package gadj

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

// maxRecord 是单条合法记录的最大字节数：
// 1 字节版本 + 4 字节计数 + MaxCount*4 字节载荷 + 1 字节校验。
// 解析器只缓存当前这一条记录，占用与输入总长度无关，恒定在 4 KB 以内。
const maxRecord = 1 + 4 + MaxCount*4 + 1

// Parser 逐字节增量解析记录流。
//
// 状态机只有三个阶段（由 n 推导，无需额外状态字段）：
//   - n == 0：等待版本字节；
//   - 1 <= n <= 1+w：拼装版本 + 计数字段；
//   - 头部完成后：继续拼装载荷（v3 含校验字节），收满一条就结算。
//
// 任何分片切法都等价于整条重算，因为计算只发生在记录完整之后，
// 分片接缝处不会产生任何（可能被丢掉的）中间结果。
type Parser struct {
	buf   [maxRecord]byte // 当前正在拼装的记录，定长不随输入增长
	n     int             // buf 中已缓存的字节数
	ver   byte            // 当前记录的版本号
	w     int             // 计数字段宽度（数值上等于版本号）
	count int             // 当前记录声明的元素数
	need  int             // 当前记录完整时的总字节数
	errs  []ErrCode       // 累计错误编号（仅在出现坏记录时才分配）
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

// reset 回到等待版本字节的初始状态。
func (p *Parser) reset() {
	p.n = 0
	p.ver = 0
	p.w = 0
	p.count = 0
	p.need = 0
}

// fail 记录一个错误编号并丢弃当前记录，回到帧起点继续解析。
func (p *Parser) fail(c ErrCode) {
	p.errs = append(p.errs, c)
	p.reset()
}

// Feed 喂入一段字节，返回本次调用内解出的各记录结果（每条记录一个值）。
// 畸形记录只产生错误编号、不产生结果，且绝不中断后续解析；error 始终为 nil。
func (p *Parser) Feed(chunk []byte) ([]float64, error) {
	var out []float64
	for _, b := range chunk {
		// 阶段一：等待版本字节。
		if p.n == 0 {
			if b < 1 || b > 3 {
				// 未知版本：只丢弃这一个字节，下一个字节重新按版本号解释。
				p.errs = append(p.errs, ErrVersion)
				continue
			}
			// 注意：计数字段宽度不等于版本号——v3 的宽度是 4。
			w, _ := width(b)
			p.ver = b
			p.w = w
			p.buf[0] = b
			p.n = 1
			continue
		}

		p.buf[p.n] = b
		p.n++

		// 阶段二：头部刚收齐，解析大端计数并判定长度。
		if p.n == 1+p.w {
			cnt := 0
			for i := 0; i < p.w; i++ {
				cnt = cnt<<8 | int(p.buf[1+i])
			}
			if cnt > MaxCount {
				// 头部即可判定超长，直接作废；后续字节按新记录重新同步。
				p.fail(ErrTooLong)
				continue
			}
			p.count = cnt
			p.need = 1 + p.w + cnt*4
			if p.ver == 3 {
				p.need++ // v3 末尾还有 1 字节校验和
			}
		}

		// 阶段三：整条记录收齐，校验并结算。
		if p.n == p.need {
			bodyStart := 1 + p.w
			bodyEnd := bodyStart + p.count*4
			if p.ver == 3 {
				var sum byte
				for i := bodyStart; i < bodyEnd; i++ {
					sum += p.buf[i]
				}
				if sum != p.buf[bodyEnd] {
					p.fail(ErrChecksum)
					continue
				}
			}
			out = append(out, adjacentDiffSum(p.buf[bodyStart:bodyEnd]))
			p.reset()
		}
	}
	return out, nil
}

// adjacentDiffSum 计算小端 uint32 序列相邻差绝对值之和。
// 用 uint64 做差与累加，避免 uint32 相减回绕及 256 个元素累加溢出。
func adjacentDiffSum(body []byte) float64 {
	if len(body) < 4 {
		return 0 // 空记录或单元素记录：没有相邻对
	}
	prev := uint64(body[0]) | uint64(body[1])<<8 |
		uint64(body[2])<<16 | uint64(body[3])<<24
	var sum uint64
	for off := 4; off < len(body); off += 4 {
		cur := uint64(body[off]) | uint64(body[off+1])<<8 |
			uint64(body[off+2])<<16 | uint64(body[off+3])<<24
		if cur >= prev {
			sum += cur - prev
		} else {
			sum += prev - cur
		}
		prev = cur
	}
	return float64(sum)
}

// Close 结束解析：若仍有未收齐的记录残留，上报一次截断错误。
func (p *Parser) Close() error {
	if p.n > 0 {
		p.fail(ErrTrunc)
	}
	return nil
}

// Errors 返回错误编号序列。
func (p *Parser) Errors() []ErrCode {
	return p.errs
}
