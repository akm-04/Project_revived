package mids

import "sort"

type Transport string
type Direction string
type Encoding string
type Status string

const (
	HTTP                  Transport = "HTTP_API"
	TCP                   Transport = "TCP_REALTIME"
	GM                    Transport = "GM_OTHER"
	UnclassifiedTransport Transport = "UNCLASSIFIED"

	C2S              Direction = "CLIENT_TO_SERVER"
	S2C              Direction = "SERVER_TO_CLIENT"
	UnknownDirection Direction = "UNCLASSIFIED"

	Ordinary        Encoding = "URLENCODED_JSON_FORM"
	ZlibMultipart   Encoding = "ZLIB_MULTIPART"
	UploadMultipart Encoding = "UPLOAD_MULTIPART"
	AMF3            Encoding = "AMF3"
	UnknownEncoding Encoding = "UNCLASSIFIED"

	KnownUnresearched       Status = "KNOWN_SYMBOL_UNRESEARCHED"
	ResearchedUnimplemented Status = "RESEARCHED_UNIMPLEMENTED"
	ProtocolImplemented     Status = "PROTOCOL_IMPLEMENTED_DOMAIN_UNBOUND"
)

const (
	MIDChatFromPlayer uint16 = 514
	MIDChatFromFriend uint16 = 516
	// MIDIllusionNotice is the stock 518 team-room push.
	MIDIllusionNotice  uint16 = 518
	MIDSendChatMessage uint16 = 32782
	MIDChatMessage     uint16 = 32783
	MIDWorldNotice     uint16 = 32784
	// MIDGuildFightNotice is the stock Guild Campaign push (I9_GUILD_CAMPAIGN_V1 C16).
	MIDGuildFightNotice uint16 = 36853
	MIDPlayerNotice     uint16 = 36854
	MIDForceReload      uint16 = 36855
	MIDGuildBroadcast   uint16 = 36863
	// MIDActivityBroadcast and MIDSystemBroadcast are the stock lobby marquee
	// pushes (4096/4101). The client maps both to events and indexes params.msg.
	MIDActivityBroadcast uint16 = 4096
	MIDSystemBroadcast   uint16 = 4101

	MIDTCPLogin          uint16 = 32771
	MIDChatRoomEntered   uint16 = 32779
	MIDSocketHeartbeat   uint16 = 32797
	MIDUploadSpaceAvatar uint16 = 1844
	// MID2 and MID20480 are source-proven UpdateScene HTTP-plane numbers.
	// They intentionally do not appear in app/common/network/mid.lua.
	MIDVersionCheck    uint16 = 2
	MIDCenterDiscovery uint16 = 20480
	// MIDRechargeTap is private: the stock client sends nothing on a recharge tap
	// (I9_COMMERCE_CHARGE_V1 C3), so the future OTA bridge calls this number.
	MIDRechargeTap uint16 = 32000
	// MIDClientBattleUpload is the OTA hook's client-run battle result upload
	// (CLIENT_BATTLE_ROUTE_V3 ruling 14). The stock client never sends it.
	MIDClientBattleUpload uint16 = 9901
	// MIDClientBenchPush and MIDClientBenchUpload are the bench harness wires
	// (CLIENT_BENCH_V2, 2026-12-08): the real client-battle job push and the one
	// end-of-run summary the phone answers. Results travel over MID 9901. The
	// stock client never sends or receives them.
	MIDClientBenchPush   uint16 = 9902
	MIDClientBenchUpload uint16 = 9903
)

var sourcePlaneAliases = map[uint16][]string{
	MIDVersionCheck:       {"UPDATE_VERSION_CHECK"},
	MIDCenterDiscovery:    {"CENTER_DISCOVERY"},
	MIDRechargeTap:        {"PRESERVATION_RECHARGE_TAP"},
	MIDClientBattleUpload: {"CLIENT_BATTLE_RESULT"},
	MIDClientBenchPush:    {"CLIENT_BENCH_JOB"},
	MIDClientBenchUpload:  {"CLIENT_BENCH_SUMMARY"},
}

var zlibMIDs = map[uint16]struct{}{279: {}, 2484: {}, 535: {}, 774: {}, 1412: {}, 1570: {}, 2515: {}}

type Descriptor struct {
	MID       uint16
	Aliases   []string
	Transport Transport
	Direction Direction
	Encoding  Encoding
	Status    Status
}

func IsRealtimeNumber(mid uint16) bool { return (mid & 0x9000) == 0x8000 }
func IsGMNumber(mid uint16) bool       { return (mid & 0x9000) == 0x9000 }
func IsZlibMID(mid uint16) bool        { _, ok := zlibMIDs[mid]; return ok }

func Lookup(mid uint16) (Descriptor, bool) {
	aliases, ok := sourceAliases[mid]
	if !ok {
		aliases, ok = sourcePlaneAliases[mid]
	}
	if !ok {
		return Descriptor{}, false
	}
	d := Descriptor{MID: mid, Aliases: append([]string(nil), aliases...), Status: KnownUnresearched, Direction: C2S}
	switch {
	case IsGMNumber(mid):
		d.Transport = GM
		d.Encoding = UnknownEncoding
	case IsRealtimeNumber(mid):
		d.Transport = TCP
		d.Encoding = AMF3
		d.Status = ResearchedUnimplemented
	case mid == MIDUploadSpaceAvatar:
		d.Transport = HTTP
		d.Encoding = UploadMultipart
		d.Status = ResearchedUnimplemented
	case IsZlibMID(mid):
		d.Transport = HTTP
		d.Encoding = ZlibMultipart
		d.Status = ResearchedUnimplemented
	default:
		d.Transport = HTTP
		d.Encoding = Ordinary
	}
	switch mid {
	case MIDTCPLogin, MIDSocketHeartbeat, MIDSendChatMessage:
		d.Direction = C2S
		if mid == MIDTCPLogin || mid == MIDSocketHeartbeat {
			d.Status = ProtocolImplemented
		}
	case MIDChatRoomEntered:
		d.Direction = S2C
		d.Status = ProtocolImplemented
	case MIDChatFromPlayer, MIDChatFromFriend, MIDIllusionNotice:
		// These low-number events are explicit source-proven realtime pushes and
		// therefore override the generic numeric-plane heuristic.
		d.Transport = TCP
		d.Encoding = AMF3
		d.Direction = S2C
		d.Status = ResearchedUnimplemented
	case MIDClientBenchPush:
		// The harness push rides the realtime socket like a stock notice so the
		// S2C registry can validate it; the OTA bench patch consumes it.
		d.Transport = TCP
		d.Encoding = AMF3
		d.Direction = S2C
		d.Status = ResearchedUnimplemented
	case MIDChatMessage, MIDWorldNotice, MIDPlayerNotice, MIDForceReload, MIDGuildBroadcast, MIDGuildFightNotice, MIDActivityBroadcast, MIDSystemBroadcast:
		d.Transport = TCP
		d.Encoding = AMF3
		d.Direction = S2C
		d.Status = ResearchedUnimplemented
	}
	return d, true
}

func Known(mid uint16) bool { _, ok := Lookup(mid); return ok }
func Aliases(mid uint16) []string {
	d, ok := Lookup(mid)
	if !ok {
		return nil
	}
	return append([]string(nil), d.Aliases...)
}
func Numbers() []uint16 {
	out := make([]uint16, 0, len(sourceAliases)+len(sourcePlaneAliases))
	for n := range sourceAliases {
		out = append(out, n)
	}
	for n := range sourcePlaneAliases {
		out = append(out, n)
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}
func CatalogRevision() string { return "src64-midlua-sha256:" + CurrentSourceSHA256 }
