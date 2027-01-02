// 9RouterX — this file is part of a port maintained by https://github.com/yanstd888/ — https://t.me/aiclub_id
package providers

import "testing"

// The capacity adapter's PDF pool named ag/gemini-helium-medium and
// ag/gemini-4-hydrogen-medium, but neither passed the capability table
// (helium fell to *gemini* vision-only, *gemini-4* had no PDF), so the
// adapter injected nobody and a PDF sent to a text combo failed with a
// 400 from the text head. Both models were probed live reading a PDF
// exactly (2027-01-01); the table was wrong, not the models.
func TestGeminiHeliumHydrogenPDFCapabilities(t *testing.T) {
	helium := GetCapabilitiesForModel("ag", "gemini-helium-medium")
	if !helium.Vision || !helium.PDF {
		t.Errorf("gemini-helium-medium caps = %+v, want Vision+PDF", helium)
	}
	// Audio/video stay unclaimed for helium: hydrogen is the probed lane
	// and the adapter routes by this table.
	if helium.AudioInput || helium.VideoInput {
		t.Errorf("gemini-helium-medium caps = %+v, want no AudioInput/VideoInput claim", helium)
	}

	hydrogen := GetCapabilitiesForModel("ag", "gemini-4-hydrogen-medium")
	if !hydrogen.Vision || !hydrogen.PDF || !hydrogen.AudioInput || !hydrogen.VideoInput {
		t.Errorf("gemini-4-hydrogen-medium caps = %+v, want Vision+PDF+AudioInput+VideoInput", hydrogen)
	}

	// The gemini-4-helium alias must hit the helium row, not the generic
	// gemini-4 row: PDF is probed for helium, audio/video are not claimed.
	alias := GetCapabilitiesForModel("ag", "gemini-4-helium")
	if !alias.Vision || !alias.PDF {
		t.Errorf("gemini-4-helium caps = %+v, want Vision+PDF", alias)
	}
	if alias.AudioInput || alias.VideoInput {
		t.Errorf("gemini-4-helium caps = %+v, want no AudioInput/VideoInput claim", alias)
	}

	// Only hydrogen was probed live for PDF in the gemini-4 family; the
	// unprobed siblings must not inherit the claim.
	for _, model := range []string{"gemini-4", "gemini-4-carbon", "gemini-4-neon"} {
		if caps := GetCapabilitiesForModel("ag", model); caps.PDF {
			t.Errorf("%s caps = %+v, want no PDF claim (unprobed)", model, caps)
		}
	}
}
