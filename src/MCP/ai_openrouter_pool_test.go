package MCP

import "testing"

func orModel(id, price string) openRouterModel {
	m := openRouterModel{ID: id}
	m.Pricing.Prompt = price
	return m
}

func TestCheapestModel_Selection(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name       string
		candidates []openRouterModel
		wantID     string
		wantOK     bool
	}{
		{
			name:       "router models with price -1 are skipped",
			candidates: []openRouterModel{orModel("openrouter/fusion", "-1"), orModel("nvidia/switchyard", "-1"), orModel("cheap/model", "0.0000001")},
			wantID:     "cheap/model",
			wantOK:     true,
		},
		{
			name:       "lowest known price wins",
			candidates: []openRouterModel{orModel("a", "0.000003"), orModel("b", "0.0000002"), orModel("c", "0.00001")},
			wantID:     "b",
			wantOK:     true,
		},
		{
			name:       "known price beats price 0",
			candidates: []openRouterModel{orModel("unpriced", "0"), orModel("priced", "0.00001")},
			wantID:     "priced",
			wantOK:     true,
		},
		{
			name:       "price 0 used when nothing else qualifies",
			candidates: []openRouterModel{orModel("openrouter/auto", "-1"), orModel("unpriced", "0")},
			wantID:     "unpriced",
			wantOK:     true,
		},
		{
			name:       "only router models means no model",
			candidates: []openRouterModel{orModel("openrouter/pareto-code", "-1")},
			wantOK:     false,
		},
		{
			name:   "empty list means no model",
			wantOK: false,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, ok := cheapestModel(tc.candidates)
			if ok != tc.wantOK {
				t.Fatalf("ok = %v, want %v", ok, tc.wantOK)
			}
			if ok && got.ID != tc.wantID {
				t.Errorf("chosen = %q, want %q", got.ID, tc.wantID)
			}
		})
	}
}
