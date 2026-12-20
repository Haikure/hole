package core

import "hole/core/internal/nat"

type NATSnapshot = nat.Snapshot
type natPlan struct {
	Snapshot  NATSnapshot `json:"snapshot"`
	Addresses []string    `json:"addresses"`
}

type peerMappingRecord struct {
	Key      string          `json:"map_key"`
	ID       string          `json:"mapping_id"`
	Provider string          `json:"provider_id"`
	Consumer string          `json:"consumer_id"`
	Service  ServiceEndpoint `json:"service"`
	Expose   HostPort        `json:"expose"`
}
type iceSignalMessage struct {
	authState            *peerAuthState
	authPeer             *icePeer
	authRetry            bool
	JoinChallenge        string            `json:"join_challenge,omitempty"`
	JoinProof            *roomFrame        `json:"join_proof,omitempty"`
	NATCacheClaim        *natCacheClaim    `json:"nat_cache_claim,omitempty"`
	NATCache             *natCacheNotice   `json:"nat_cache,omitempty"`
	PunchSuccess         *natPunchSuccess  `json:"punch_success,omitempty"`
	PairCacheVersion     string            `json:"pair_cache_version,omitempty"`
	PairCache            *pairCacheNotice  `json:"pair_cache,omitempty"`
	Pair                 *pairCacheSignal  `json:"pair,omitempty"`
	PairEnd              *pairCacheEnd     `json:"pair_end,omitempty"`
	PairSuccess          *pairCacheSuccess `json:"pair_success,omitempty"`
	PeerAuth             *peerAuthMessage  `json:"peer_auth,omitempty"`
	PeerProof            *peerSignalProof  `json:"peer_proof,omitempty"`
	Declaration          *roomFrame        `json:"declaration,omitempty"`
	DiscoveryDeclaration *roomFrame        `json:"discovery_declaration,omitempty"`
	PeerDeclaration      *roomFrame        `json:"peer_declaration,omitempty"`
	RelayDeclaration     *roomFrame        `json:"relay_declaration,omitempty"`
	MemberDeclarations   []roomFrame       `json:"member_declarations,omitempty"`
	Platform             DevicePlatform    `json:"platform,omitempty"`
	PeerPlatform         DevicePlatform    `json:"peer_platform,omitempty"`
	CoreVersion          string            `json:"core_version,omitempty"`
	PeerCoreVersion      string            `json:"peer_core_version,omitempty"`
	WorkerVersion        string            `json:"worker_version,omitempty"`
	Certificate          string            `json:"certificate,omitempty"`
	RoomPublicKey        string            `json:"room_public_key,omitempty"`
	RoomFrame            *roomFrame        `json:"room_frame,omitempty"`
	RoomFrames           []roomFrame       `json:"room_frames,omitempty"`
	RoomGroups           []roomGroup       `json:"groups,omitempty"`
	StateRevision        uint64            `json:"state_revision,string,omitempty"`
	RoomControl          bool              `json:"room_control,omitempty"`
	ManualProbe          bool              `json:"manual_probe,omitempty"`
	PathUpgrade          bool              `json:"path_upgrade,omitempty"`
	ParallelStart        bool              `json:"parallel_start,omitempty"`
	ParallelRelay        *iceSignalMessage `json:"parallel_relay,omitempty"`
	UpgradeProbe         bool              `json:"upgrade_probe,omitempty"`
	UpgradeIdle          bool              `json:"upgrade_idle,omitempty"`
	UpgradeCommit        bool              `json:"upgrade_commit,omitempty"`
	PeerRelayVersion     string            `json:"peer_relay_version,omitempty"`
	PeerRelay            *peerRelayGrant   `json:"peer_relay,omitempty"`
	PathType             string            `json:"path_type,omitempty"`
	DirectOrder          string            `json:"direct_order,omitempty"`
	DirectStage          string            `json:"direct_stage,omitempty"`
	PunchSchedule        string            `json:"punch_schedule,omitempty"`
	PunchModelReuse      bool              `json:"punch_model_reuse,omitempty"`
	PunchCalibration     string            `json:"punch_calibration,omitempty"`
	PunchConePool        string            `json:"punch_cone_pool,omitempty"`
	PunchStart           string            `json:"punch_start,omitempty"`
	PunchVersion         string            `json:"punch_version,omitempty"`
	Punch                *natPunchSignal   `json:"punch,omitempty"`
	NAT                  *natPlan          `json:"nat,omitempty"`
	HoleVersion          string            `json:"hole_version,omitempty"`
	HoleDevice           string            `json:"hole_device,omitempty"`
	PeerHoleDevice       string            `json:"peer_hole_device,omitempty"`
	HoleServe            *RelayServeConfig `json:"hole_serve,omitempty"`
	RelayPlan            []relayPathStep   `json:"relay_plan,omitempty"`
	Hole                 *holeGrant        `json:"hole,omitempty"`
	SignalMessage
	SignalVersion       int                 `json:"signal_version,omitempty"`
	LeaseRenewal        bool                `json:"lease_renewal,omitempty"`
	SignalResume        bool                `json:"signal_resume,omitempty"`
	LiveConfig          bool                `json:"live_config,omitempty"`
	MemberRevision      uint64              `json:"member_revision,string,omitempty"`
	VoiceRevision       uint64              `json:"voice_revision,string,omitempty"`
	VoiceGroup          string              `json:"voice_group,omitempty"`
	VoiceServer         string              `json:"voice_server,omitempty"`
	VoiceForwardOnly    bool                `json:"voice_forward_only,omitempty"`
	Leases              []transportLease    `json:"leases,omitempty"`
	AuthMode            string              `json:"auth_mode,omitempty"`
	RuntimeID           string              `json:"runtime_id,omitempty"`
	PeerRuntimeID       string              `json:"peer_runtime_id,omitempty"`
	TransportEpoch      uint64              `json:"transport_epoch,string,omitempty"`
	TransportProfiles   []string            `json:"transport_profiles,omitempty"`
	SessionVersions     []int               `json:"session_versions,omitempty"`
	Profile             string              `json:"profile,omitempty"`
	FixedEndpoint       string              `json:"fixed_endpoint,omitempty"`
	ListenerID          string              `json:"listener_id,omitempty"`
	DialerID            string              `json:"dialer_id,omitempty"`
	SessionVersion      int                 `json:"session_version,omitempty"`
	RequestID           string              `json:"request_id,omitempty"`
	TransportID         string              `json:"transport_id,omitempty"`
	TransportGeneration uint64              `json:"transport_generation,string,omitempty"`
	ExpectedGeneration  uint64              `json:"expected_generation,string,omitempty"`
	InitiatorID         string              `json:"initiator_id,omitempty"`
	Phase               string              `json:"phase,omitempty"`
	RelayPolicy         string              `json:"relay_policy,omitempty"`
	RelayEnabled        *bool               `json:"relay_enabled,omitempty"`
	RelayOnly           bool                `json:"relay_only,omitempty"`
	PeerRelayOnly       bool                `json:"peer_relay_only,omitempty"`
	RelayRequired       bool                `json:"relay_required,omitempty"`
	RelayOnlyPolicy     string              `json:"relay_only_policy,omitempty"`
	RelayOrder          []string            `json:"relay_order"`
	PeerRelayOrder      []string            `json:"peer_relay_order,omitempty"`
	RelayRound          *int                `json:"relay_round,omitempty"`
	RelayPairing        string              `json:"relay_pairing,omitempty"`
	ToPeerID            string              `json:"to_peer_id,omitempty"`
	Ufrag               string              `json:"ufrag,omitempty"`
	Pwd                 string              `json:"pwd,omitempty"`
	ICECandidate        string              `json:"candidate,omitempty"`
	EndOfCandidates     bool                `json:"end_of_candidates,omitempty"`
	Mappings            []peerMappingRecord `json:"mappings,omitempty"`
	Voice               bool                `json:"voice,omitempty"`
	RoomState           []voiceRoomMember   `json:"members,omitempty"`
	LeaseUntil          int64               `json:"lease_until,string,omitempty"`
	ExpiresAt           int64               `json:"expire_at,string,omitempty"`
	RefreshAt           int64               `json:"refresh_at,string,omitempty"`
	TTLSecs             int                 `json:"ttl,omitempty"`
	ICEServers          []ICEServer         `json:"ice_servers,omitempty"`
	RetryAfterMS        int                 `json:"retry_after_ms,omitempty"`
}

type voiceRoomMember struct {
	Declaration           *roomFrame             `json:"declaration,omitempty"`
	Services              []ServiceAdvertisement `json:"services,omitempty"`
	DeviceName            string                 `json:"device_name"`
	Platform              DevicePlatform         `json:"platform,omitempty"`
	Voice                 bool                   `json:"voice"`
	RuntimeID             string                 `json:"runtime_id,omitempty"`
	CoreVersion           string                 `json:"core_version,omitempty"`
	WorkerVersion         string                 `json:"worker_version,omitempty"`
	ObservedWorkerVersion string                 `json:"observed_worker_version,omitempty"`
	SignalRecovering      bool                   `json:"signal_recovering"`
	Certificate           string                 `json:"certificate,omitempty"`
	CertFingerprint       string                 `json:"cert_fingerprint,omitempty"`
	TransportEpoch        uint64                 `json:"transport_epoch,string,omitempty"`
	SignalOnline          bool                   `json:"signal_online"`
	GroupID               string                 `json:"group_id,omitempty"`
}

type transportLease struct {
	TransportID string `json:"transport_id"`
	Generation  uint64 `json:"transport_generation,string"`
	Until       int64  `json:"lease_until,string"`
}

func (m iceSignalMessage) localAuthorization() bool {
	return modernSoftware(m.CoreVersion) && modernSoftware(m.PeerCoreVersion) && modernSoftware(m.WorkerVersion)
}

type PeerTransportSnapshot struct {
	SendLoss         *SendLossSnapshot    `json:"send_loss,omitempty"`
	ReceiveLoss      *SendLossSnapshot    `json:"receive_loss,omitempty"`
	QUICLoss         *SendLossSnapshot    `json:"quic_loss,omitempty"`
	Bandwidth        *BandwidthSnapshot   `json:"bandwidth,omitempty"`
	PunchDiagnostics []NATPunchDiagnostic `json:"punch_diagnostics,omitempty"`

	PortMapping        nat.MappingSnapshot `json:"port_mapping"`
	LocalNAT           NATSnapshot         `json:"local_nat"`
	PeerNAT            NATSnapshot         `json:"peer_nat"`
	RelayDevice        string              `json:"relay_device,omitempty"`
	RelayEndpoint      string              `json:"relay_endpoint,omitempty"`
	RelayAccessAddress string              `json:"relay_access_address,omitempty"`
	PeerID             string              `json:"peer_id"`
	Platform           DevicePlatform      `json:"platform,omitempty"`
	TransportID        string              `json:"transport_id"`
	Generation         uint64              `json:"generation,string"`
	Profile            string              `json:"profile"`
	FixedEndpoint      string              `json:"fixed_endpoint,omitempty"`
	ListenerID         string              `json:"listener_id,omitempty"`
	DialerID           string              `json:"dialer_id,omitempty"`
	Voice              bool                `json:"voice,omitempty"`
	State              string              `json:"state"`
	Phase              string              `json:"phase"`
	PathType           string              `json:"path_type,omitempty"`
	LocalType          string              `json:"local_type,omitempty"`
	RemoteType         string              `json:"remote_type,omitempty"`
	// ObservedLocalAddress is confirmed by the authenticated peer on the active
	// path. Unlike LocalAddress, it never falls back to a socket or candidate.
	ObservedLocalAddress string `json:"observed_local_address,omitempty"`

	// LocalRelayProtocol is the TURN access protocol used by this process.
	// RelayProtocol is kept as a compatibility alias for older hosts.
	LocalRelayProtocol  string   `json:"local_relay_protocol,omitempty"`
	LocalAddress        string   `json:"local_address,omitempty"`
	RemoteAddress       string   `json:"remote_address,omitempty"`
	RelayProtocol       string   `json:"relay_protocol,omitempty"`
	RemoteRelayProtocol string   `json:"remote_relay_protocol,omitempty"`
	RelaySide           string   `json:"relay_side,omitempty"`
	RelayPolicy         string   `json:"relay_policy,omitempty"`
	RelayOrder          []string `json:"relay_order,omitempty"`
	PeerRelayOrder      []string `json:"peer_relay_order,omitempty"`
	RelayRound          int      `json:"relay_round,omitempty"`
	RelayOrderFallback  bool     `json:"relay_order_fallback,omitempty"`
	AddressFamily       string   `json:"address_family,omitempty"`
	LocalCandidates     int      `json:"local_candidates"`
	RemoteCandidates    int      `json:"remote_candidates"`
	MappingCount        int      `json:"mapping_count"`
	ActiveChannels      int      `json:"active_channels"`
	ConnectMS           int64    `json:"connect_ms,string"`
	BytesSent           uint64   `json:"bytes_sent,string"`
	BytesReceived       uint64   `json:"bytes_received,string"`
	DroppedDatagrams    uint64   `json:"dropped_datagrams,string"`
	RetryCount          uint64   `json:"retry_count,string"`
	LeaseUntil          int64    `json:"lease_until,string"`
	TURNExpiresAt       int64    `json:"turn_expires_at,string"`
	RelayState          string   `json:"relay_state,omitempty"`
	Error               *Fault   `json:"error,omitempty"`
	RTTMS               int64    `json:"rtt_ms,string"`
	PendingPhase        string   `json:"pending_phase,omitempty"`
	// DatagramLimit is the largest QUIC DATAGRAM payload the active connection
	// accepts right now; it grows with path MTU discovery on direct paths.
	DatagramLimit  int                     `json:"datagram_limit,omitempty"`
	CandidatePairs []CandidatePairSnapshot `json:"candidate_pairs,omitempty"`
}
