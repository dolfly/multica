package handler

// Independent QA edge-case tests for DO-246 env parsing (TO, cross-validation
// pass). file_upload_limits_test.go covers the happy-path table; this file
// probes the boundaries the acceptance criteria name — the 4 GiB clamp edge,
// zero/negative/overflow inputs, and unit-spelling quirks — plus the 413
// message formatter at those same edges.

import "testing"

func TestConfiguredMaxUploadSizeCeilingEdges(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		raw  string
		want int64
	}{
		// The ceiling itself must NOT be clamped — only values above it.
		{name: "ceiling exact GiB", raw: "4GiB", want: MaxUploadSizeCeiling},
		{name: "ceiling exact MiB", raw: "4096MiB", want: MaxUploadSizeCeiling},
		{name: "ceiling exact bytes", raw: "4294967296", want: MaxUploadSizeCeiling},
		{name: "one byte above ceiling clamps", raw: "4294967297", want: MaxUploadSizeCeiling},
		{name: "huge multiplier clamps before overflow", raw: "1024GiB", want: MaxUploadSizeCeiling},
		// Digit strings that overflow int64 must fall back, not wrap.
		{name: "int64 overflow falls back", raw: "99999999999999999999", want: DefaultMaxUploadSize},
		{name: "int64 overflow with unit falls back", raw: "99999999999999999999GiB", want: DefaultMaxUploadSize},
		// Unit spellings: GB/MB/KB are binary units per the env doc, and the
		// parser is case-insensitive.
		{name: "decimal-spelled GB is binary", raw: "1GB", want: 1 << 30},
		{name: "lowercase unit", raw: "1024kib", want: 1 << 20},
		{name: "bare B suffix", raw: "1048576B", want: 1 << 20},
		{name: "single byte", raw: "1B", want: 1},
		// Zero in any spelling is invalid and falls back.
		{name: "zero bytes falls back", raw: "0B", want: DefaultMaxUploadSize},
		{name: "zero padded falls back", raw: "00", want: DefaultMaxUploadSize},
		{name: "zero with unit falls back", raw: "0MiB", want: DefaultMaxUploadSize},
		// Negative with a unit never reaches the sign check: the digit scan
		// stops at '-', leaving an empty number.
		{name: "negative with unit falls back", raw: "-5MiB", want: DefaultMaxUploadSize},
		// A single-letter unit that is not a real one.
		{name: "unknown short unit", raw: "1g", want: DefaultMaxUploadSize},
		{name: "doubled unit suffix", raw: "1GiBB", want: DefaultMaxUploadSize},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := ConfiguredMaxUploadSize(tc.raw); got != tc.want {
				t.Fatalf("ConfiguredMaxUploadSize(%q) = %d, want %d", tc.raw, got, tc.want)
			}
		})
	}
}

// TestConfiguredMaxUploadSizeSpaceBetweenNumberAndUnit pins down a deliberate
// cross-check: the Go parser trims whitespace before the unit, so "10 GB" is
// accepted here — while the web build-time parser
// (packages/core/constants/upload.ts parseMaxUploadBytes) rejects the same
// string and falls back to 100 MiB. The two parsers are fed by DIFFERENT
// variables (MULTICA_MAX_UPLOAD_BYTES vs NEXT_PUBLIC_MAX_UPLOAD_BYTES), so an
// operator writing "1 GB" with a space would get a 1 GiB API behind a 100 MiB
// browser guard. Documented as a known asymmetry, asserted so it cannot
// silently change.
func TestConfiguredMaxUploadSizeSpaceBetweenNumberAndUnit(t *testing.T) {
	t.Parallel()
	if got := ConfiguredMaxUploadSize("1 GB"); got != 1<<30 {
		t.Fatalf("ConfiguredMaxUploadSize(%q) = %d, want %d (Go accepts the space; the web parser does not)", "1 GB", got, 1<<30)
	}
}

func TestMaxUploadSizeCeilingBoundary(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name       string
		configured int64
		want       int64
	}{
		{name: "ceiling exact passes through", configured: MaxUploadSizeCeiling, want: MaxUploadSizeCeiling},
		{name: "ceiling plus one clamps", configured: MaxUploadSizeCeiling + 1, want: MaxUploadSizeCeiling},
		{name: "one below ceiling passes through", configured: MaxUploadSizeCeiling - 1, want: MaxUploadSizeCeiling - 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			h := &Handler{cfg: Config{MaxUploadSizeBytes: tc.configured}}
			if got := h.maxUploadSize(); got != tc.want {
				t.Fatalf("maxUploadSize() = %d, want %d", got, tc.want)
			}
		})
	}
}

func TestFormatUploadLimitEdges(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		size int64
		want string
	}{
		{size: MaxUploadSizeCeiling, want: "4 GiB"},
		{size: 150 << 20, want: "150 MiB"},
		{size: 1, want: "1 bytes"},
		{size: 1025, want: "1025 bytes"},
		{size: (1 << 30) + 12345, want: "1073754169 bytes"}, // non-round mixes render as bytes
	} {
		if got := formatUploadLimit(tc.size); got != tc.want {
			t.Fatalf("formatUploadLimit(%d) = %q, want %q", tc.size, got, tc.want)
		}
	}
}
