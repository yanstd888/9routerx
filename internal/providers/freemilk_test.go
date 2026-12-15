package providers

import (
	"slices"
	"strings"
	"testing"
)

func TestFreeMilkRegistry(t *testing.T) {
	p, ok := ProviderRegistry["freemilk"]
	if !ok || p.ID != "freemilk" || p.Alias != "fm" || p.Name != "FreeMilk" || p.Category != CategoryFree || p.AuthType != "oauth" || !slices.Equal(p.ServiceKinds, []string{"llm"}) {
		t.Fatal("missing FreeMilk OAuth metadata")
	}
	if ResolveAlias("fm") != p.ID || GetProviderAlias(p.ID) != "fm" || IsNoAuthProvider(p.ID) {
		t.Error("incorrect authenticated routing alias")
	}
	if p.Notice == nil || p.Notice.SignupURL == "" || !strings.Contains(p.Notice.Text, "FREEMILK_ENABLED") {
		t.Error("missing setup notice")
	}
	want := []string{"claude-opus-5.5-promo", "kimi-k3.1-pro-promo", "glm-5.3-flash", "deepseek-v4.1-flash-1017", "deepseek-v4.1-flash-1214", "gpt-6-luna"}
	for _, id := range []string{p.ID, p.Alias} {
		t.Run(id, func(t *testing.T) {
			if got := GetProviderModels(id); !slices.Equal(got, want) {
				t.Errorf("models = %v, want %v", got, want)
			}
		})
	}
}
