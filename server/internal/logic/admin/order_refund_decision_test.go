package admin

import "testing"

func TestRefundDecisionRequiresCreditAndChannelFundsToMatch(t *testing.T) {
	if amount, err := refundDecision(&refundVerification{Credited: 80, Refundable: 80}); err != nil || amount != 80 {
		t.Fatalf("matching amounts: refundDecision() = %v, %v; want 80, nil", amount, err)
	}
	if amount, err := refundDecision(&refundVerification{Credited: 100, Refundable: 80}); err == nil || amount != 0 {
		t.Fatalf("mismatched credited/channel funds: refundDecision() = %v, %v; want manual review", amount, err)
	}
}
