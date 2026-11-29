package llm

import "testing"

func TestDefaultActiveProviderByOS(t *testing.T) {
	providers := map[ProviderType]ProviderConfig{
		ProviderOMLX:   {DefaultModel: "mlx-model"},
		ProviderOllama: {DefaultModel: "gguf-model"},
		ProviderStrata: {DefaultModel: "strata-model"},
	}
	cases := []struct {
		goos string
		want ProviderType
	}{
		{"darwin", ProviderOMLX},
		{"windows", ProviderOllama},
		{"linux", ProviderOllama},
		{"freebsd", ProviderStrata},
	}
	for _, tc := range cases {
		if got := defaultActiveProvider(tc.goos, providers); got != tc.want {
			t.Fatalf("defaultActiveProvider(%q) = %q, want %q", tc.goos, got, tc.want)
		}
	}
}

func TestDefaultActiveProviderFallsBackWhenModelUnset(t *testing.T) {
	providers := map[ProviderType]ProviderConfig{
		ProviderOMLX:   {},
		ProviderOllama: {DefaultModel: ""},
		ProviderStrata: {DefaultModel: "strata-model"},
	}
	if got := defaultActiveProvider("darwin", providers); got != ProviderStrata {
		t.Fatalf("darwin without OMLX_MODEL = %q, want strata fallback", got)
	}
	if got := defaultActiveProvider("linux", providers); got != ProviderStrata {
		t.Fatalf("linux without OLLAMA_MODEL = %q, want strata fallback", got)
	}
}

func TestDefaultActiveProviderUnknownOSFallsBack(t *testing.T) {
	providers := map[ProviderType]ProviderConfig{
		ProviderOMLX:   {DefaultModel: "mlx-model"},
		ProviderOllama: {DefaultModel: "gguf-model"},
		ProviderStrata: {DefaultModel: "strata-model"},
	}
	if got := defaultActiveProvider("plan9", providers); got != ProviderStrata {
		t.Fatalf("unknown OS = %q, want strata", got)
	}
}
