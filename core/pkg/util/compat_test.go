package util

import (
	"testing"
)

func TestGetRegion(t *testing.T) {
	tests := map[string]struct {
		labels map[string]string
		envKey string
		envVal string
		want   string
		found  bool
	}{
		"topology region": {
			labels: map[string]string{"topology.kubernetes.io/region": "ru-central1"},
			want:   "ru-central1",
			found:  true,
		},
		"deprecated region": {
			labels: map[string]string{"failure-domain.beta.kubernetes.io/region": "ru-central1"},
			want:   "ru-central1",
			found:  true,
		},
		"zone is not implicitly region": {
			labels: map[string]string{"topology.kubernetes.io/zone": "ru-central1-a"},
			want:   "",
			found:  false,
		},
		"configured label": {
			labels: map[string]string{"topology.kubernetes.io/zone": "ru-central1-a"},
			envKey: "NODE_REGION_LABEL",
			envVal: "topology.kubernetes.io/zone",
			want:   "ru-central1-a",
			found:  true,
		},
		"configured custom label": {
			labels: map[string]string{"custom/region": "ru-central1"},
			envKey: "NODE_REGION_LABEL",
			envVal: "custom/region",
			want:   "ru-central1",
			found:  true,
		},
		"configured label missing": {
			labels: map[string]string{"topology.kubernetes.io/region": "ru-central1"},
			envKey: "NODE_REGION_LABEL",
			envVal: "custom/region",
			want:   "",
			found:  false,
		},
		"missing": {
			labels: map[string]string{},
			want:   "",
			found:  false,
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			if tt.envKey != "" {
				t.Setenv(tt.envKey, tt.envVal)
			}
			got, found := GetRegion(tt.labels)
			if found != tt.found || got != tt.want {
				t.Fatalf("GetRegion() = (%q, %v), want (%q, %v)", got, found, tt.want, tt.found)
			}
		})
	}
}

func TestGetZoneConfiguredLabel(t *testing.T) {
	t.Setenv("NODE_ZONE_LABEL", "custom/zone")
	if got, ok := GetZone(map[string]string{"custom/zone": "ru-central1-a"}); !ok || got != "ru-central1-a" {
		t.Fatalf("GetZone() = (%q, %v), want (%q, true)", got, ok, "ru-central1-a")
	}
}

func TestGetArchType(t *testing.T) {
	type args struct {
		labels map[string]string
	}
	tests := map[string]struct {
		args  args
		want  string
		found bool
	}{
		"amd64 beta": {
			args: args{
				labels: map[string]string{
					"beta.kubernetes.io/arch": "amd64",
				},
			},
			want:  "amd64",
			found: true,
		},
		"arm64 beta": {
			args: args{
				labels: map[string]string{
					"beta.kubernetes.io/arch": "arm64",
				},
			},
			want:  "arm64",
			found: true,
		},
		"amd64": {
			args: args{
				labels: map[string]string{
					"kubernetes.io/arch": "amd64",
				},
			},
			want:  "amd64",
			found: true,
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			got, found := GetArchType(tt.args.labels)
			if found != tt.found {
				t.Errorf("GetArchType() error = %v, wantErr %v", found, tt.found)
				return
			}
			if got != tt.want {
				t.Errorf("GetArchType() got = %v, want %v", got, tt.want)
			}
		})
	}
}
