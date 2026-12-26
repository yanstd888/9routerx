// 9RouterX — ported & modified by https://github.com/yanstd888/ — https://t.me/aiclub_id
package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestMemoryLimitFromEnvOrFile pins the lookup order: the process environment
// wins, and when it is unset the value is read from the .env in the working
// directory (the install layout beside the executable uses the same file).
func TestMemoryLimitFromEnvOrFile(t *testing.T) {
	t.Run("environment wins", func(t *testing.T) {
		t.Setenv("9ROUTERX_GOMEMLIMIT", "1500MiB")
		if got := MemoryLimitFromEnvOrFile(); got != "1500MiB" {
			t.Fatalf("got %q, want %q", got, "1500MiB")
		}
	})

	t.Run("falls back to .env in working directory", func(t *testing.T) {
		t.Setenv("9ROUTERX_GOMEMLIMIT", "")
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, ".env"), []byte("9ROUTERX_GOMEMLIMIT=1800MiB\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		t.Chdir(dir)
		if got := MemoryLimitFromEnvOrFile(); got != "1800MiB" {
			t.Fatalf("got %q, want %q", got, "1800MiB")
		}
	})

	t.Run("unset everywhere stays unset", func(t *testing.T) {
		t.Setenv("9ROUTERX_GOMEMLIMIT", "")
		t.Chdir(t.TempDir())
		if got := MemoryLimitFromEnvOrFile(); got != "" {
			t.Fatalf("got %q, want empty", got)
		}
	})
}

// TestEffectiveMemoryLimitRequest pins the built-in default (~1800 MiB) and
// the rule that an explicit operator value always wins. The pure
// WithHost variant takes host RAM as a parameter so the bound is testable on
// any machine, including CI boxes with far more memory than a router.
func TestEffectiveMemoryLimitRequest(t *testing.T) {
	const (
		mib = int64(1) << 20
		gib = int64(1) << 30
	)
	cases := []struct {
		name     string
		raw      string
		host     int64
		expected string
	}{
		{"explicit override wins", "1500MiB", 16 * gib, "1500MiB"},
		{"explicit override wins on tiny host", "1500MiB", gib, "1500MiB"},
		{"explicit override trimmed", " 700MiB ", 16 * gib, "700MiB"},
		{"default on large host", "", 16 * gib, "1800MiB"},
		{"default on 4GiB host", "", 4 * gib, "1800MiB"},
		{"default bounded on 2GiB host", "", 2 * gib, "1638MiB"},
		{"default bounded on 1GiB host", "", gib, "819MiB"},
		{"default bounded on 512MiB host", "", 512 * mib, "409MiB"},
		{"unknown host uses built-in default", "", 0, "1800MiB"},
		{"negative host treated as unknown", "", -1, "1800MiB"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := EffectiveMemoryLimitRequestWithHost(tc.raw, tc.host)
			if got != tc.expected {
				t.Fatalf("EffectiveMemoryLimitRequestWithHost(%q, %d) = %q, want %q", tc.raw, tc.host, got, tc.expected)
			}
		})
	}
}

// TestDefaultMemoryLimitBytes pins the host-memory fraction itself: 80% of
// physical RAM, never above the 1800 MiB ceiling.
func TestDefaultMemoryLimitBytes(t *testing.T) {
	const (
		mib = int64(1) << 20
		gib = int64(1) << 30
	)
	cases := []struct {
		name string
		host int64
		want int64
	}{
		{"unknown host", 0, 1800 * mib},
		{"large host", 16 * gib, 1800 * mib},
		{"exactly at ceiling", 2250 * mib, 1800 * mib},
		{"2GiB host", 2 * gib, 1638 * mib},
		{"1GiB host", gib, 819 * mib},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := DefaultMemoryLimitBytes(tc.host)
			if got != tc.want {
				t.Fatalf("DefaultMemoryLimitBytes(%d) = %d MiB, want %d MiB", tc.host, got/mib, tc.want/mib)
			}
		})
	}
}

// TestMemInfoTotalBytes parses the Linux /proc/meminfo shape used to bound
// the cap on the small-box deployment target.
func TestMemInfoTotalBytes(t *testing.T) {
	cases := []struct {
		name string
		data string
		want int64
	}{
		{"memtotal first", "MemTotal:       16384256 kB\nMemFree: 1 kB\n", 16384256 << 10},
		{"memtotal later", "MemFree: 1 kB\nMemAvailable: 2 kB\nMemTotal:\t1024 kB\n", 1024 << 10},
		{"missing", "MemFree: 1 kB\n", 0},
		{"malformed", "MemTotal: nonsense kB\n", 0},
		{"empty", "", 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := memInfoTotalBytes([]byte(tc.data)); got != tc.want {
				t.Fatalf("memInfoTotalBytes() = %d, want %d", got, tc.want)
			}
		})
	}
}

// TestCgroupMemoryBytes parses container limits; a cgroup limit, when
// present, is the tighter bound for a gateway running in a container.
func TestCgroupMemoryBytes(t *testing.T) {
	cases := []struct {
		name string
		data string
		want int64
	}{
		{"cgroup v2 unlimited", "max\n", 0},
		{"cgroup v2 bytes", "1073741824\n", 1073741824},
		{"cgroup v1 bytes", "536870912\n", 536870912},
		{"empty", "", 0},
		{"malformed", "not-a-number\n", 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := cgroupMemoryBytes([]byte(tc.data)); got != tc.want {
				t.Fatalf("cgroupMemoryBytes() = %d, want %d", got, tc.want)
			}
		})
	}
}

// TestMemoryLimitFromEnvOrFileDoesNotApplyDefault keeps the two concerns
// separate: the lookup returns the operator's raw request, the default is
// applied by EffectiveMemoryLimitRequest.
func TestMemoryLimitFromEnvOrFileDoesNotApplyDefault(t *testing.T) {
	t.Setenv("9ROUTERX_GOMEMLIMIT", "")
	t.Chdir(t.TempDir())
	if got := strings.TrimSpace(MemoryLimitFromEnvOrFile()); got != "" {
		t.Fatalf("lookup must stay empty when unset, got %q", got)
	}
	if got := EffectiveMemoryLimitRequest(""); got == "" {
		t.Fatal("effective request must carry the built-in default when raw is empty")
	}
}
