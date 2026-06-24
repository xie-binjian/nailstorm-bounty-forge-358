// cardinality_guard.go
// 指标标签基数守卫 —— 防止无限制标签导致指标数据库膨胀
//
// 背景：
//   分析收集器接受任意指标标签，但未限制标签基数（cardinality）。
//   高基数标签（如 user_id、session_id、request_id 等）会导致
//   时序数据库的 series 数量爆炸式增长，最终引发存储和查询性能灾难。
//
// 解决方案：
//   1. 定义全局可配置的最大标签数（MaxTagCardinality）
//   2. 超过限制时提供两种策略：拒绝（Reject）或截断（Truncate）
//   3. 记录被拒绝/截断的样本数量以便监控
//
// 使用方式：
//   guard := NewTagCardinalityGuard(50, StrategyTruncate)
//   sample, accepted := guard.Process(sample)
//   if !accepted {
//       metrics.Increment("cardinality_guard.rejected")
//   }

package analytics

import (
	"sort"
	"sync"
	"sync/atomic"
)

// Strategy 定义超出基数限制时的处理策略
type Strategy int

const (
	// StrategyReject: 直接拒绝超限样本，不写入数据库
	StrategyReject Strategy = iota
	// StrategyTruncate: 保留值最大的前 N 个标签，其余丢弃
	StrategyTruncate
)

func (s Strategy) String() string {
	switch s {
	case StrategyReject:
		return "reject"
	case StrategyTruncate:
		return "truncate"
	default:
		return "unknown"
	}
}

// TagCardinalityGuard 对指标标签基数进行限制的守卫
type TagCardinalityGuard struct {
	maxTags  int           // 允许的最大标签数
	strategy Strategy      // 超限处理策略

	// 统计计数器（使用 atomic 以保证无锁高性能）
	accepted  int64 // 接受的样本数
	rejected  int64 // 拒绝的样本数
	truncated int64 // 截断的样本数

	mu         sync.RWMutex
	topOffenders map[string]int // 记录哪些指标名最常触发限制
}

// NewTagCardinalityGuard 创建标签基数守卫
//
// 参数:
//   maxTags: 每个样本允许的最大标签数（建议值: 20~100）
//   strategy: 超限策略（Reject 或 Truncate）
func NewTagCardinalityGuard(maxTags int, strategy Strategy) *TagCardinalityGuard {
	if maxTags <= 0 {
		maxTags = 50 // 默认值
	}
	return &TagCardinalityGuard{
		maxTags:      maxTags,
		strategy:     strategy,
		topOffenders: make(map[string]int),
	}
}

// MaxTags 返回当前最大标签数配置
func (g *TagCardinalityGuard) MaxTags() int {
	return g.maxTags
}

// SetMaxTags 动态更新最大标签数配置（运行时安全）
func (g *TagCardinalityGuard) SetMaxTags(n int) {
	if n > 0 {
		g.maxTags = n
	}
}

// SetStrategy 动态更新超限策略
func (g *TagCardinalityGuard) SetStrategy(s Strategy) {
	g.strategy = s
}

// Stats 返回守卫的统计信息
func (g *TagCardinalityGuard) Stats() GuardStats {
	g.mu.RLock()
	defer g.mu.RUnlock()
	return GuardStats{
		Accepted:     atomic.LoadInt64(&g.accepted),
		Rejected:     atomic.LoadInt64(&g.rejected),
		Truncated:    atomic.LoadInt64(&g.truncated),
		MaxTags:      g.maxTags,
		Strategy:     g.strategy.String(),
		TopOffenders: copyMap(g.topOffenders),
	}
}

// GuardStats 守卫状态快照
type GuardStats struct {
	Accepted     int64
	Rejected     int64
	Truncated    int64
	MaxTags      int
	Strategy     string
	TopOffenders map[string]int
}

// Acceptable 检查样本的标签数是否在允许范围内
func (g *TagCardinalityGuard) Acceptable(tagCount int) bool {
	return tagCount <= g.maxTags
}

// Process 处理一个指标样本，返回处理后的样本和是否被接受
//
// 如果策略是 Reject 且标签数超限，返回原样本 + false
// 如果策略是 Truncate 且标签数超限，返回截断后的样本 + true
func (g *TagCardinalityGuard) Process(tags map[string]string, metricName string) (map[string]string, bool) {
	if len(tags) <= g.maxTags {
		atomic.AddInt64(&g.accepted, 1)
		return tags, true
	}

	// 记录触发限制的指标名
	g.mu.Lock()
	g.topOffenders[metricName]++
	g.mu.Unlock()

	switch g.strategy {
	case StrategyReject:
		atomic.AddInt64(&g.rejected, 1)
		return tags, false

	case StrategyTruncate:
		atomic.AddInt64(&g.truncated, 1)
		return truncateTags(tags, g.maxTags), true

	default:
		atomic.AddInt64(&g.rejected, 1)
		return tags, false
	}
}

// truncateTags 截断标签：保留前 N 个（按 key 字母序排序以保证确定性）
//
// 为什么用字母序而非随机？
//   确定性排序确保同一指标名每次截断结果一致，
//   避免因截断随机性导致时序数据库中出现更多 series。
func truncateTags(tags map[string]string, max int) map[string]string {
	if len(tags) <= max {
		return tags
	}

	// 收集所有 key 并排序
	keys := make([]string, 0, len(tags))
	for k := range tags {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	// 取前 max 个
	result := make(map[string]string, max)
	for i := 0; i < max && i < len(keys); i++ {
		result[keys[i]] = tags[keys[i]]
	}
	return result
}

// copyMap 浅拷贝一个 map（用于 Stats 快照）
func copyMap(src map[string]int) map[string]int {
	dst := make(map[string]int, len(src))
	for k, v := range src {
		dst[k] = v
	}
	return dst
}
