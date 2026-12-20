package config

import "testing"

func TestThinkingConfigurationRejectsDisableAndKeepsIndependentEffort(t *testing.T) {
	for _, section := range []string{"openai", "compress_openai"} {
		if _, err := loadBudgetConfig(t, section+":\n  thinking:\n    type: disabled\n"); err == nil {
			t.Fatal("disabled THINK accepted")
		}
		if _, err := loadBudgetConfig(t, section+":\n  reasoning_effort: invalid\n"); err == nil {
			t.Fatal("unsupported effort accepted")
		}
	}
	cfg, err := loadBudgetConfig(t, "openai:\n  reasoning_effort: max\ncompress_openai:\n  reasoning_effort: low\n")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.OpenAI.ReasoningEffort != "max" || cfg.CompressOpenAI.ReasoningEffort != "low" || cfg.OpenAI.Thinking.Type != "enabled" || cfg.CompressOpenAI.Thinking.Type != "enabled" {
		t.Fatal("explicit per-model effort overridden or thinking disabled")
	}
}

func TestModelDefaultsAndExplicitOverrides(t *testing.T) {
	for _, tc := range []struct {
		yaml   string
		window int
		temp   float64
	}{
		{"workspace: .\n", 512000, 1},
		{"openai:\n  model: org/DeepSeek-V3\n", 1048576, 1},
		{"openai:\n  base_url: https://api.deepseek.com/v1\n", 1048576, 1},
		{"openai:\n  model: deepseek-chat\n  temperature: 0\n  max_context_tokens: 131072\n", 131072, 0},
	} {
		cfg, err := loadBudgetConfig(t, tc.yaml)
		if err != nil {
			t.Fatal(err)
		}
		if cfg.OpenAI.MaxContextTokens != tc.window || cfg.OpenAI.MaxOutputTokens != 32768 || cfg.OpenAI.Temperature != tc.temp || cfg.Agent.CompressAtRatio != .8 || cfg.OpenAI.ReasoningEffort != "high" {
			t.Errorf("incorrect defaults for %q", tc.yaml)
		}
	}
	for _, effort := range []string{"minimal", "min", "low", "medium", "high", "xhigh", "max"} {
		cfg, err := loadBudgetConfig(t, "openai:\n  reasoning_effort: "+effort+"\ncompress_openai:\n  reasoning_effort: "+effort+"\n")
		if err != nil {
			t.Fatal(err)
		}
		want := effort
		if want == "min" {
			want = "minimal"
		}
		if cfg.OpenAI.ReasoningEffort != want || cfg.CompressOpenAI.ReasoningEffort != want {
			t.Fatalf("lost %s effort", effort)
		}
	}
}
