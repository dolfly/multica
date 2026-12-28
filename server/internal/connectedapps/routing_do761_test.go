package connectedapps

import "testing"

// TO (DO-761 rd_test) supplementary routing cases: pin the routing-rule
// shapes the unified directory's acceptance criteria rely on, beyond the
// dev-covered single/both/neither/master-switch cases in routing_test.go.

// TestRouteChannelsMixedMethodsDualChannel pins that when the two sides offer
// the same app with different connect methods (Composio oauth, OpenConnector
// key), both channels come back in preference order, each keeping its own
// method. The connect dialog relies on exactly this pair to render the
// channel choice and to show the key form only for the gateway side.
func TestRouteChannelsMixedMethodsDualChannel(t *testing.T) {
	got := RouteChannels("openweather",
		map[string]string{"openweather": "oauth"},
		map[string]string{"openweather": "key"})
	want := []AppChannel{
		{Channel: ChannelComposio, ConnectMethod: "oauth"},
		{Channel: ChannelOpenConnector, ConnectMethod: "key"},
	}
	if len(got) != len(want) {
		t.Fatalf("RouteChannels = %+v, want %+v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("RouteChannels[%d] = %+v, want %+v", i, got[i], want[i])
		}
	}
}

// TestRouteChannelsOpenConnectorKeyOnly pins the single-channel shape that
// drives the inline key flow: an app only the self-hosted gateway offers,
// with a key method, must come back as exactly one openconnector/key channel
// (the UI then skips the channel selector and shows the key form directly).
func TestRouteChannelsOpenConnectorKeyOnly(t *testing.T) {
	got := RouteChannels("17track",
		map[string]string{"github": "oauth"},
		map[string]string{"17track": "key", "github": "oauth"})
	if len(got) != 1 || got[0] != (AppChannel{Channel: ChannelOpenConnector, ConnectMethod: "key"}) {
		t.Fatalf("RouteChannels = %+v, want the single openconnector/key channel", got)
	}
}

// TestRouteChannelsNormalizesInputSlug pins that a display-form slug
// (surrounding whitespace, mixed case) still matches the normalized catalog
// keys, so a hand-typed or URL-carried slug cannot silently lose a channel.
func TestRouteChannelsNormalizesInputSlug(t *testing.T) {
	composio := map[string]string{"github": "oauth"}
	openconnector := map[string]string{"github": "oauth"}
	got := RouteChannels("  GitHub ", composio, openconnector)
	if len(got) != 2 {
		t.Fatalf("RouteChannels(whitespace/case) = %+v, want both channels", got)
	}
}

// TestRouteChannelsBothCatalogsEmpty pins the both-switches-off shape: no
// side offers the app, so no channel comes back (the app is simply absent
// from the unified directory).
func TestRouteChannelsBothCatalogsEmpty(t *testing.T) {
	if got := RouteChannels("github", nil, nil); len(got) != 0 {
		t.Fatalf("RouteChannels with both sides empty = %+v, want none", got)
	}
	if got := RouteChannels("github", map[string]string{}, map[string]string{}); len(got) != 0 {
		t.Fatalf("RouteChannels with empty maps = %+v, want none", got)
	}
}
