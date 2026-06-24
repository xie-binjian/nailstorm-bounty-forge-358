// cardinality_guard_test.go
// 标签基数守卫的测试套件

package analytics

import (
	"testing"
)

func TestNewTagCardinalityGuard_Defaults(t *testing.T) {
	guard := NewTagCardinalityGuard(0, StrategyReject)
	if guard.MaxTags() != 50 {
		t.Errorf("零值应使用默认 50，实际: %d", guard.MaxTags())
	}
}

func TestTagCardinalityGuard_AcceptWithinLimit(t *testing.T) {
	guard := NewTagCardinalityGuard(10, StrategyReject)
	tags := map[string]string{
		"host": "server-01", "region": "us-east-1",
		"service": "market", "env": "production",
	}
	result, accepted := guard.Process(tags, "api_requests_total")
	if !accepted {
		t.Error("标签数未超限，应被接受")
	}
	if len(result) != 4 {
		t.Errorf("应保留全部 4 个标签，实际: %d", len(result))
	}
}

func TestTagCardinalityGuard_RejectExcess(t *testing.T) {
	guard := NewTagCardinalityGuard(3, StrategyReject)
	tags := map[string]string{
		"a": "1", "b": "2", "c": "3", "d": "4", "e": "5",
	}
	_, accepted := guard.Process(tags, "test_metric")
	if accepted {
		t.Error("超过限制的样本应被拒绝")
	}

	stats := guard.Stats()
	if stats.Rejected != 1 {
		t.Errorf("应记录 1 次拒绝，实际: %d", stats.Rejected)
	}
}

func TestTagCardinalityGuard_TruncateExcess(t *testing.T) {
	guard := NewTagCardinalityGuard(3, StrategyTruncate)
	tags := map[string]string{
		"z": "last", "a": "first", "m": "middle", "extra1": "x", "extra2": "y",
	}
	result, accepted := guard.Process(tags, "test_metric")
	if !accepted {
		t.Error("截断策略下应接受样本")
	}
	if len(result) != 3 {
		t.Errorf("应截断到 3 个标签，实际: %d", len(result))
	}
	// 字母序排序：a, extra1, extra2, m, z → 保留 a, extra1, extra2
	if _, ok := result["a"]; !ok {
		t.Error("字母序最小的 'a' 应被保留")
	}
}

func TestTagCardinalityGuard_TruncateIsDeterministic(t *testing.T) {
	guard := NewTagCardinalityGuard(4, StrategyTruncate)
	tags := map[string]string{
		"b": "2", "a": "1", "d": "4", "c": "3", "e": "5", "f": "6",
	}
	// 运行两次，结果应一致
	result1, _ := guard.Process(tags, "metric")
	result2, _ := guard.Process(tags, "metric")
	if len(result1) != len(result2) {
		t.Error("两次截断结果应一致")
	}
	for k := range result1 {
		if _, ok := result2[k]; !ok {
			t.Errorf("key '%s' 在两次截断中不一致", k)
		}
	}
}

func TestTagCardinalityGuard_StatsTracking(t *testing.T) {
	guard := NewTagCardinalityGuard(2, StrategyReject)

	// 2 个标签：应接受
	guard.Process(map[string]string{"a": "1", "b": "2"}, "metric_ok")
	// 5 个标签：应拒绝
	guard.Process(map[string]string{"a": "1", "b": "2", "c": "3", "d": "4", "e": "5"}, "metric_bad")

	stats := guard.Stats()
	if stats.Accepted != 1 {
		t.Errorf("应有 1 个接受，实际: %d", stats.Accepted)
	}
	if stats.Rejected != 1 {
		t.Errorf("应有 1 个拒绝，实际: %d", stats.Rejected)
	}
	if stats.TopOffenders["metric_bad"] != 1 {
		t.Errorf("应记录 metric_bad 为违规者")
	}
}

func TestTagCardinalityGuard_DynamicConfig(t *testing.T) {
	guard := NewTagCardinalityGuard(5, StrategyReject)
	guard.SetMaxTags(10)
	if guard.MaxTags() != 10 {
		t.Error("SetMaxTags 应生效")
	}
	guard.SetStrategy(StrategyTruncate)
	stats := guard.Stats()
	if stats.Strategy != "truncate" {
		t.Error("SetStrategy 应生效")
	}
}

func TestTagCardinalityGuard_ExactBoundary(t *testing.T) {
	// 刚好等于限制时，应接受
	guard := NewTagCardinalityGuard(3, StrategyReject)
	tags := map[string]string{"a": "1", "b": "2", "c": "3"}
	_, accepted := guard.Process(tags, "metric")
	if !accepted {
		t.Error("标签数刚好等于限制时应被接受")
	}
}

func TestTruncateTags_EmptyMap(t *testing.T) {
	result := truncateTags(map[string]string{}, 5)
	if len(result) != 0 {
		t.Error("空 map 截断后应为空")
	}
}

func TestTruncateTags_WithinLimit(t *testing.T) {
	tags := map[string]string{"a": "1", "b": "2"}
	result := truncateTags(tags, 5)
	if len(result) != 2 {
		t.Error("未超限时不应截断")
	}
}

// ---- 基准测试（Benchmark）----

func BenchmarkTagCardinalityGuard_Accept(b *testing.B) {
	guard := NewTagCardinalityGuard(50, StrategyReject)
	tags := map[string]string{"a": "1", "b": "2", "c": "3"}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		guard.Process(tags, "bench_metric")
	}
}

func BenchmarkTagCardinalityGuard_Reject(b *testing.B) {
	guard := NewTagCardinalityGuard(5, StrategyReject)
	tags := make(map[string]string, 100)
	for i := 0; i < 100; i++ {
		tags[string(rune('a'+i%26))+string(rune('0'+i/26))] = "v"
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		guard.Process(tags, "bench_metric")
	}
}

func BenchmarkTruncateTags(b *testing.B) {
	tags := make(map[string]string, 100)
	for i := 0; i < 100; i++ {
		tags[string(rune('a'+i%26))+string(rune('0'+i/26))] = "v"
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		truncateTags(tags, 20)
	}
}
