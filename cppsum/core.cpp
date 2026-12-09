#include "core.hpp"

namespace core {

namespace {

// 单条记录载荷值数量上限：1024 * 4B = 4 KiB。
// 解析本身不缓存载荷（流式累加），工作内存与记录长度无关。
constexpr std::uint32_t kMaxPayloadValues = 1024;

// 每次 parse 开始时清空；除此之外解析器不持有任何跨调用状态，
// 因此三种版本混排、多次调用之间状态不会串。
std::vector<int> g_last_errors;

inline std::uint32_t read_be(const std::uint8_t* p, std::size_t width) {
  std::uint32_t v = 0;
  for (std::size_t i = 0; i < width; ++i) v = static_cast<std::uint32_t>((v << 8) | p[i]);
  return v;
}

inline std::uint32_t read_le32(const std::uint8_t* p) {
  return static_cast<std::uint32_t>(p[0]) |
         (static_cast<std::uint32_t>(p[1]) << 8) |
         (static_cast<std::uint32_t>(p[2]) << 16) |
         (static_cast<std::uint32_t>(p[3]) << 24);
}

}  // namespace

std::vector<double> parse(const std::uint8_t* data, std::size_t n) {
  g_last_errors.clear();
  std::vector<double> sums;  // 仅有的堆分配：API 要求的输出
  if (data == nullptr || n == 0) return sums;

  std::size_t pos = 0;
  while (pos < n) {
    const std::uint8_t version = data[pos];

    // 错误 3：版本号不支持。只吃掉一个版本字节，从下一字节继续重新同步。
    if (version != 1 && version != 2 && version != 3) {
      g_last_errors.push_back(3);
      ++pos;
      continue;
    }

    const std::size_t width = version == 1 ? 1 : (version == 2 ? 2 : 4);

    // 错误 4：连长度头都不完整（截断记录必在缓冲尾部，之后无法再定位记录）。
    if (static_cast<std::uint64_t>(n) - pos < 1ull + width) {
      g_last_errors.push_back(4);
      break;
    }

    const std::uint32_t count = read_be(data + pos + 1, width);

    // 错误 1：长度超上限，优先于截断判定。
    if (count > kMaxPayloadValues) {
      g_last_errors.push_back(1);
      // 用 uint64 计算声明长度，避免 32 位平台上 4*count 溢出。
      const std::uint64_t extent =
          1ull + width + 4ull * count + (version == 3 ? 1ull : 0ull);
      if (static_cast<std::uint64_t>(n) - pos >= extent) {
        // 声明的整条记录仍在缓冲内：跳过它，继续解析后续记录。
        pos += static_cast<std::size_t>(extent);
        continue;
      }
      break;  // 声明范围超出缓冲：后续字节归属无法判断，停止。
    }

    const std::size_t payload_bytes = 4 * static_cast<std::size_t>(count);
    const std::size_t tail = version == 3 ? 1 : 0;
    const std::uint64_t record_size = 1ull + width + payload_bytes + tail;

    // 错误 4：记录截断。
    if (static_cast<std::uint64_t>(n) - pos < record_size) {
      g_last_errors.push_back(4);
      break;
    }

    const std::uint8_t* payload = data + pos + 1 + width;

    // 单遍流式扫描：数值和（uint64 精确累加）与 v3 字节校验和同时算出，
    // 不缓存任何载荷字节，工作内存 O(1)。
    std::uint64_t value_sum = 0;
    std::uint8_t byte_sum = 0;
    for (std::uint32_t i = 0; i < count; ++i) {
      const std::uint8_t* q = payload + 4 * i;
      value_sum += read_le32(q);
      for (int b = 0; b < 4; ++b) byte_sum = static_cast<std::uint8_t>(byte_sum + q[b]);
    }

    // 错误 2：校验不符。整条记录都在缓冲内，跳过它后继续解析。
    if (version == 3 && byte_sum != payload[payload_bytes]) {
      g_last_errors.push_back(2);
      pos += static_cast<std::size_t>(record_size);
      continue;
    }

    // count <= 1024、每项 <= 2^32-1，总和 < 2^42，double 可精确表示。
    sums.push_back(static_cast<double>(value_sum));
    pos += static_cast<std::size_t>(record_size);
  }

  return sums;
}

const std::vector<int>& errors() {
  return g_last_errors;
}

}  // namespace core
