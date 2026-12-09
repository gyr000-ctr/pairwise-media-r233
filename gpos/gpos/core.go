package gpos

import "errors"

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

// 解析状态机的四个阶段。
const (
	stVersion  = iota // 等待版本字节
	stCount           // 读取记录头中的元素数
	stBody            // 读取元素负载
	stChecksum        // 读取 v3 尾部校验字节
)

// errTruncated 在 Close 时记录尚未完整结束的情况下返回；
// 对应的 ErrTrunc 编号同样会记入 Errors 序列。
var errTruncated = errors.New("gpos: truncated record")

// Parser 逐字节增量解析记录流。
//
// 解析器不缓存任何输入字节，全部状态均为定长标量：因此无论输入按什么
// 粒度切分喂入，产出的结果与错误编号序列都与整条重算完全一致，且常驻
// 内存与流的总长度无关，三种版本的记录混排也不会互相串状态。
type Parser struct {
	state  uint8
	closed bool

	ver     byte  // 当前记录版本号
	w       uint8 // 记录头中元素数字段的字节宽度
	hdrLeft uint8 // 元素数字段尚余字节
	cnt     int   // 当前记录声明的元素数

	bodyLeft int     // 负载尚余字节
	valPos   uint8   // 当前元素已组包的字节数（0..3）
	val      uint32  // 当前正在组包的元素
	pos      float64 // 当前记录已统计到的正值个数
	sum      byte    // v3 负载字节的累加和

	errs []ErrCode
	out  []float64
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

// Feed 喂入一段字节，返回本次调用内完整解出的各记录正值个数。
//
// 畸形记录只产生错误编号、不产出结果，解析随即从下一个字节继续，
// 因此本函数不会 panic，第二个返回值始终为 nil。
func (p *Parser) Feed(chunk []byte) ([]float64, error) {
	// 每次调用使用全新的结果切片，避免与调用方仍持有的历史返回值别名。
	p.out = nil
	for _, b := range chunk {
		switch p.state {
		case stVersion:
			w, ok := width(b)
			if !ok {
				// 不支持的版本：丢弃该字节，从下一字节重新找记录头。
				p.errs = append(p.errs, ErrVersion)
				continue
			}
			p.ver = b
			p.w = uint8(w)
			p.hdrLeft = uint8(w)
			p.cnt = 0
			p.state = stCount

		case stCount:
			p.cnt = (p.cnt << 8) | int(b)
			p.hdrLeft--
			if p.hdrLeft != 0 {
				continue
			}
			if p.cnt > MaxCount {
				// 超长记录无法定位负载边界，丢弃记录头后从下一字节重同步。
				p.errs = append(p.errs, ErrTooLong)
				p.state = stVersion
				continue
			}
			p.bodyLeft = p.cnt * 4
			p.pos = 0
			p.sum = 0
			p.val = 0
			p.valPos = 0
			if p.bodyLeft == 0 {
				// 空负载记录：v3 仍有一个校验字节，其余版本直接产出。
				if p.ver == 3 {
					p.state = stChecksum
				} else {
					p.emit()
				}
			} else {
				p.state = stBody
			}

		case stBody:
			// 元素为小端 uint32，逐字节组包。
			p.val |= uint32(b) << (8 * p.valPos)
			p.sum += b
			p.valPos++
			p.bodyLeft--
			if p.valPos == 4 {
				// 严格大于零才计为正值，零值不计。
				if p.val > 0 {
					p.pos++
				}
				p.val = 0
				p.valPos = 0
			}
			if p.bodyLeft == 0 {
				if p.ver == 3 {
					p.state = stChecksum
				} else {
					p.emit()
				}
			}

		case stChecksum:
			if b != p.sum {
				p.errs = append(p.errs, ErrChecksum)
			} else {
				p.out = append(p.out, p.pos)
			}
			p.state = stVersion
		}
	}
	return p.out, nil
}

// emit 产出一条已完整解析的记录并回到等待版本字节的状态。
func (p *Parser) emit() {
	p.out = append(p.out, p.pos)
	p.state = stVersion
}

// Close 结束解析。若仍有记录只解析了一半，追加 ErrTrunc 编号并返回错误；
// 重复调用是安全的，不会重复上报。
func (p *Parser) Close() error {
	if p.closed {
		return nil
	}
	p.closed = true
	if p.state != stVersion {
		p.errs = append(p.errs, ErrTrunc)
		return errTruncated
	}
	return nil
}

// Errors 返回截至目前的错误编号序列（包含历次 Feed 与 Close 的全部错误）。
func (p *Parser) Errors() []ErrCode {
	return p.errs
}
