package main

import "testing"

// BenchmarkPlanJourney plans trips between Mataró stops as /api/plan does,
// without live arrivals or street walking.
func BenchmarkPlanJourney(b *testing.B) {
	ensurePlannerTestSchedules(b)
	r := newMataroTestRouter(b)
	for _, bc := range []struct{ name, from, to string }{
		{"two trips", "1001", "1177"},
		{"four trips", "1001", "1002"},
		{"names", "Hospital de Mataró", "TecnoCampus"},
	} {
		b.Run(bc.name, func(b *testing.B) {
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				plan, err := r.planJourney(nil, bc.from, bc.to, planOptions{
					preference: "fastest", departureDate: "2026-12-21", departureTime: "10:00",
				})
				if err != nil || len(plan.Arr("itineraries")) == 0 {
					b.Fatalf("no plan: %v", err)
				}
			}
		})
	}
}
