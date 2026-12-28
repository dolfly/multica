package connectedapps

// Connect channel names (DO-753 unified app directory). An app is reachable
// through one or both channels; a channel only appears when its side actually
// offers the app, so a disabled side simply drops its exclusive apps.
const (
	ChannelComposio      = "composio"
	ChannelOpenConnector = "openconnector"
)

// AppChannel is one connect channel an app offers, with the method a member
// uses to connect it through that channel.
type AppChannel struct {
	Channel       string `json:"channel"`        // "composio" | "openconnector"
	ConnectMethod string `json:"connect_method"` // "oauth" | "key"
}

// RouteChannels computes the connect channels available for slug from the two
// catalogs. Each map is keyed by NormalizeSlug and holds that channel's
// connect method. Channels come back in preference order (Composio first). The
// three routing rules the unified directory relies on fall out of the inputs:
//
//   - one side supports it → that side's channel only;
//   - both sides support it → both channels, so the UI can offer a choice;
//   - a side whose master switch is off contributes nothing, so it only loses
//     the apps exclusive to it.
func RouteChannels(slug string, composio, openconnector map[string]string) []AppChannel {
	slug = NormalizeSlug(slug)
	out := make([]AppChannel, 0, 2)
	if method, ok := composio[slug]; ok {
		out = append(out, AppChannel{Channel: ChannelComposio, ConnectMethod: method})
	}
	if method, ok := openconnector[slug]; ok {
		out = append(out, AppChannel{Channel: ChannelOpenConnector, ConnectMethod: method})
	}
	return out
}
