package connectedapps

import "testing"

func TestRouteChannels(t *testing.T) {
	composio := map[string]string{"github": "oauth", "openweather": "key"}
	openconnector := map[string]string{"github": "oauth", "airtable": "oauth", "17track": "key"}

	cases := []struct {
		name string
		slug string
		want []AppChannel
	}{
		{
			name: "composio only",
			slug: "openweather",
			want: []AppChannel{{Channel: ChannelComposio, ConnectMethod: "key"}},
		},
		{
			name: "openconnector only",
			slug: "17track",
			want: []AppChannel{{Channel: ChannelOpenConnector, ConnectMethod: "key"}},
		},
		{
			name: "both sides",
			slug: "GitHub",
			want: []AppChannel{
				{Channel: ChannelComposio, ConnectMethod: "oauth"},
				{Channel: ChannelOpenConnector, ConnectMethod: "oauth"},
			},
		},
		{
			name: "neither side",
			slug: "nope",
			want: nil,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := RouteChannels(tc.slug, composio, openconnector)
			if len(got) != len(tc.want) {
				t.Fatalf("RouteChannels(%q) = %+v, want %+v", tc.slug, got, tc.want)
			}
			for i := range got {
				if got[i] != tc.want[i] {
					t.Fatalf("RouteChannels(%q)[%d] = %+v, want %+v", tc.slug, i, got[i], tc.want[i])
				}
			}
		})
	}
}

// TestRouteChannelsMasterSwitchOff pins the "total switch off only closes that
// side's exclusive apps" rule: an empty side map (its switch is off) drops its
// exclusive apps but leaves shared apps on the remaining channel.
func TestRouteChannelsMasterSwitchOff(t *testing.T) {
	composio := map[string]string{"github": "oauth", "openweather": "key"}

	// OpenConnector switch off → its exclusive apps are gone; the shared app
	// stays composio-only.
	got := RouteChannels("github", composio, nil)
	if len(got) != 1 || got[0].Channel != ChannelComposio {
		t.Fatalf("shared app with OC off = %+v", got)
	}
	if got := RouteChannels("17track", composio, nil); len(got) != 0 {
		t.Fatalf("OC-exclusive app with OC off = %+v", got)
	}

	// Composio switch off → its exclusive apps are gone; the shared app stays
	// openconnector-only.
	if got := RouteChannels("github", nil, map[string]string{"github": "oauth", "17track": "key"}); len(got) != 1 || got[0].Channel != ChannelOpenConnector {
		t.Fatalf("shared app with composio off = %+v", got)
	}
	if got := RouteChannels("openweather", nil, map[string]string{"github": "oauth", "17track": "key"}); len(got) != 0 {
		t.Fatalf("composio-exclusive app with composio off = %+v", got)
	}
}
