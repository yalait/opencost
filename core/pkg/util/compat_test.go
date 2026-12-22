package util

import (
	"testing"
)

func TestGetRegion(t *testing.T) {
	t.Setenv("NODE_REGION_FROM_ZONE", "true")
	tests := map[string]struct {
		labels map[string]string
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
		"zone fallback enabled": {
			labels: map[string]string{"topology.kubernetes.io/zone": "ru-central1-a"},
			want:   "ru-central1",
			found:  true,
		},
		"zone fallback deprecated enabled": {
			labels: map[string]string{"failure-domain.beta.kubernetes.io/zone": "ru-central1-b"},
			want:   "ru-central1",
			found:  true,
		},
		"missing": {
			labels: map[string]string{},
			want:   "",
			found:  false,
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			got, found := GetRegion(tt.labels)
			if found != tt.found || got != tt.want {
				t.Fatalf("GetRegion() = (%q, %v), want (%q, %v)", got, found, tt.want, tt.found)
			}
		})
	}
}

func TestGetRegionFromZoneDisabled(t *testing.T) {
	t.Setenv("NODE_REGION_FROM_ZONE", "false")
	got, found := GetRegion(map[string]string{"topology.kubernetes.io/zone": "ru-central1-a"})
	if found || got != "" {
		t.Fatalf("GetRegion() = (%q, %v), want (\"\", false)", got, found)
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
