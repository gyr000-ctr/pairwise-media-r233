#include "core.hpp"

namespace core {
namespace {

// 记录载荷上限，按“值的个数”计（每个值 4 字节，故约 4 KB 载荷）。
// 超过上限即报错误 1；上限本身也让整个解析只依赖常数级工作区。
constexpr std::size_t kMaxValues = 1024;

// 上次 parse 的错误编号；按题面约定，每次解析前清空。
std::vector<int>& error_slot() {
  static std::vector<int> errors;
  return errors;
}

// 大端读取长度字段。
inline std::size_t load_be(const std::uint8_t* p, std::size_t width) {
  std::size_t v = 0;
  for (std::size_t k = 0; k < width; ++k) v = (v << 8) | p[k];
  return v;
}

// 小端读取一个 4 字节值。
inline std::uint32_t load_le(const std::uint8_t* p) {
  return static_cast<std::uint32_t>(p[0]) |
         (static_cast<std::uint32_t>(p[1]) << 8) |
         (static_cast<std::uint32_t>(p[2]) << 16) |
         (static_cast<std::uint32_t>(p[3]) << 24);
}

// 版本号对应的长度字段宽度；非 {1,2,3} 返回 0，表示版本不受支持。
inline std::size_t width_of(std::uint8_t ver) {
  switch (ver) {
    case 1: return 1;
    case 2: return 2;
    case 3: return 4;
    default: return 0;
  }
}

}  // namespace

std::vector<double> parse(const std::uint8_t* data, std::size_t n) {
  std::vector<double> out;
  std::vector<int>& errors = error_slot();
  errors.clear();
  if (data == nullptr) return out;

  // 逐记录流式解析：每条记录的累加器在记录开始时重置，不跨记录、不跨版本；
  // 因此任意切法得到的结果都恰好是整条结果的前缀，且工作区为常数级。
  std::size_t pos = 0;
  while (pos < n) {
    const std::uint8_t ver = data[pos];
    const std::size_t w = width_of(ver);
    if (w == 0) {
      // 未知版本：长度字段宽度无从得知，跳过版本字节后继续尝试后续记录。
      errors.push_back(3);
      ++pos;
      continue;
    }

    if (n - pos - 1 < w) {
      // 长度字段本身不完整：截断，且后面没有可继续解析的位置。
      errors.push_back(4);
      break;
    }
    const std::size_t count = load_be(data + pos + 1, w);  // 值的个数
    const std::size_t hdr = 1 + w;

    if (count > kMaxValues) {
      // 长度超限优先于截断判定：即便数据不足也报错误 1。
      errors.push_back(1);
      const std::size_t avail = n - pos - hdr;  // 头之后的剩余字节
      if (count > avail / 4) {
        pos = n;  // 声明的记录体不可能完整存在。
      } else {
        pos += hdr + 4 * count;
      }
      continue;
    }

    const std::size_t body = 4 * count;            // 载荷字节数
    const std::size_t tail = (ver == 3) ? 1 : 0;   // 版本 3 尾部 1 字节校验和
    if (n - pos - hdr < body + tail) {
      errors.push_back(4);
      break;  // 截断发生在末尾，之后没有可重新同步的位置。
    }
    const std::uint8_t* payload = data + pos + hdr;

    if (ver == 3) {
      std::uint8_t sum = 0;
      for (std::size_t k = 0; k < body; ++k) {
        sum = static_cast<std::uint8_t>(sum + payload[k]);
      }
      if (sum != payload[body]) {
        errors.push_back(2);
        pos += hdr + body + tail;  // 边界已知，跳过坏记录继续解析。
        continue;
      }
    }

    // 本记录的均值：独立重算，与数据如何切分无关。
    double total = 0.0;
    for (std::size_t k = 0; k < count; ++k) {
      total += static_cast<double>(load_le(payload + 4 * k));
    }
    out.push_back(count == 0 ? 0.0 : total / static_cast<double>(count));
    pos += hdr + body + tail;
  }
  return out;
}

const std::vector<int>& errors() {
  return error_slot();
}

}  // namespace core
