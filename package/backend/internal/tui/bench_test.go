package tui

import "testing"

func BenchmarkViewBusy(b *testing.B) {
	m := newTestModel(scenes()["busy"], "en", true, 120, 30)
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_ = m.View()
	}
}

func BenchmarkViewLog(b *testing.B) {
	m := newTestModel(scenes()["busy"], "en", true, 160, 45)
	m.page = pageLog
	m.logView.level = levelDebug
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_ = m.View()
	}
}
