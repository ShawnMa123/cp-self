package clipboard

import "testing"

func TestShouldIgnoreByPrivacy(t *testing.T) {
	cases := []struct {
		name string
		sig  PrivacySignals
		want bool
	}{
		{
			name: "normal clip allowed",
			sig:  PrivacySignals{},
			want: false,
		},
		{
			name: "can include = 1 allowed",
			sig: PrivacySignals{
				HasCanIncludeInHistory: true,
				CanIncludeRaw:          []byte{1, 0, 0, 0},
			},
			want: false,
		},
		{
			name: "can include = 0 ignored",
			sig: PrivacySignals{
				HasCanIncludeInHistory: true,
				CanIncludeRaw:          []byte{0, 0, 0, 0},
			},
			want: true,
		},
		{
			name: "exclude monitor ignored",
			sig: PrivacySignals{
				HasExcludeMonitor: true,
			},
			want: true,
		},
		{
			name: "viewer ignore ignored",
			sig: PrivacySignals{
				HasViewerIgnore: true,
			},
			want: true,
		},
		{
			name: "concealed type ignored",
			sig: PrivacySignals{
				HasConcealedType: true,
			},
			want: true,
		},
		{
			name: "self anti-loop ignored",
			sig: PrivacySignals{
				HasSelfIgnore: true,
			},
			want: true,
		},
	}

	for _, tc := range cases {
		if got := ShouldIgnoreByPrivacy(tc.sig); got != tc.want {
			t.Errorf("%s: got %v, want %v", tc.name, got, tc.want)
		}
	}
}
