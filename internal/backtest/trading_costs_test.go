package backtest

import "testing"

func TestCalculateFillCostsBuy(t *testing.T) {
	policy := TradingCostPolicy{ID: "custom-cost-v1", Version: 1, FeeRate: "0.001", SpreadBPS: 20, SlippageBPS: 10}
	got, err := CalculateFillCosts(policy, FillCostInput{ReferencePrice: "100", Quantity: "2", Side: OrderSideBuy})
	if err != nil {
		t.Fatalf("calculate fill costs: %v", err)
	}
	if got.ExecutedPrice != "100.2" || got.ReferenceNotional != "200" || got.ExecutedNotional != "200.4" ||
		got.SpreadCost != "0.2" || got.SlippageCost != "0.2" || got.Fee != "0.2004" || got.TotalCost != "0.6004" {
		t.Fatalf("unexpected buy breakdown: %+v", got)
	}
}

func TestCalculateFillCostsSell(t *testing.T) {
	policy := TradingCostPolicy{ID: "custom-cost-v1", Version: 1, FeeRate: "0.001", SpreadBPS: 20, SlippageBPS: 10}
	got, err := CalculateFillCosts(policy, FillCostInput{ReferencePrice: "100", Quantity: "2", Side: OrderSideSell})
	if err != nil {
		t.Fatalf("calculate fill costs: %v", err)
	}
	if got.ExecutedPrice != "99.8" || got.ExecutedNotional != "199.6" || got.Fee != "0.1996" || got.TotalCost != "0.5996" {
		t.Fatalf("unexpected sell breakdown: %+v", got)
	}
}

func TestCalculateFillCostsRejectsInvalidInputs(t *testing.T) {
	valid := TradingCostPolicy{ID: "custom-cost-v1", Version: 1, FeeRate: "0"}
	cases := []struct {
		name   string
		policy TradingCostPolicy
		input  FillCostInput
	}{
		{"negative fee", TradingCostPolicy{ID: "x", Version: 1, FeeRate: "-1"}, FillCostInput{ReferencePrice: "10", Quantity: "1", Side: OrderSideBuy}},
		{"invalid side", valid, FillCostInput{ReferencePrice: "10", Quantity: "1", Side: "hold"}},
		{"zero price", valid, FillCostInput{ReferencePrice: "0", Quantity: "1", Side: OrderSideBuy}},
		{"zero quantity", valid, FillCostInput{ReferencePrice: "10", Quantity: "0", Side: OrderSideBuy}},
		{"nonpositive sell price", TradingCostPolicy{ID: "x", Version: 1, FeeRate: "0", SpreadBPS: 10000, SlippageBPS: 10000}, FillCostInput{ReferencePrice: "10", Quantity: "1", Side: OrderSideSell}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := CalculateFillCosts(tc.policy, tc.input); err == nil {
				t.Fatal("expected invalid input rejection")
			}
		})
	}
}

func TestDefaultTradingCostPolicyIsZeroCostBaseline(t *testing.T) {
	policy := DefaultTradingCostPolicy()
	if err := policy.Validate(); err != nil {
		t.Fatalf("default policy rejected: %v", err)
	}
	if policy.FeeRate != "0" || policy.SpreadBPS != 0 || policy.SlippageBPS != 0 {
		t.Fatalf("unexpected default: %+v", policy)
	}
}
