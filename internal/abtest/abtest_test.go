package abtest

import "testing"

func TestGuardrail(t *testing.T) {
	// Variant much worse than control -> guardrail fires.
	if !Guardrail(50, 100, 10, 100) {
		t.Fatal("expected guardrail to fire")
	}
	// Variant better -> no fire.
	if Guardrail(50, 100, 80, 100) {
		t.Fatal("guardrail should not fire for better variant")
	}
	// Empty sample -> no fire.
	if Guardrail(0, 0, 0, 0) {
		t.Fatal("guardrail should not fire on empty samples")
	}
}
