package core

import (
	"bytes"
	"errors"
	"fmt"
	"gopkg.in/yaml.v3"
	"io"
	"net"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

type Config struct {
	// CLI documents carry signaling settings under server and room settings under room.
	// Runtime requests keep their versioned flat identity fields at the host boundary.
	ServerURL           string          `yaml:"-"`
	Room                string          `yaml:"-"`
	Token               string          `yaml:"-"`
	Password            string          `yaml:"-"`
	DeviceName          string          `yaml:"device_name"`
	CandidateInterfaces []string        `yaml:"candidate_interfaces"`
	CandidateAddresses  []string        `yaml:"candidate_addresses"`
	Provide             []Provide       `yaml:"provide"`
	Consume             []Consume       `yaml:"consume"`
	SessionTimeout      time.Duration   `yaml:"session_timeout"`
	Transport           TransportConfig `yaml:"transport"`
	ICE                 ICEConfig       `yaml:"ice"`
	TURN                TURNConfig      `yaml:"turn"`
	Relay               RelayConfig     `yaml:"relay" json:"relay"`
	Voice               VoiceConfig     `yaml:"voice" json:"voice"`
}

// ServerSettings and RoomSettings are the identity blocks in portable CLI documents.
type ServerSettings struct {
	URL      string `json:"url" yaml:"url"`
	Password string `json:"password,omitempty" yaml:"password,omitempty"`
}

type RoomSettings struct {
	Name     string `json:"name" yaml:"name"`
	Password string `json:"password,omitempty" yaml:"password,omitempty"`
}

// VoiceConfig controls the optional room voice mesh. Media format and
// transport details remain fixed in the protocol for compatibility.
type VoiceConfig struct {
	Enabled bool   `yaml:"enabled" json:"enabled"`
	Group   string `yaml:"group,omitempty" json:"group,omitempty"`
	// Server selects the MC world forwarding topology. Empty preserves the mesh.
	Server      string `yaml:"server,omitempty" json:"server,omitempty"`
	ForwardOnly bool   `yaml:"forward_only,omitempty" json:"forward_only,omitempty"`
}

// Provide 声明本机向房间内其他设备提供的服务。
type Provide struct {
	ID      string          `yaml:"id" json:"id"`
	Service ServiceEndpoint `yaml:"service" json:"service"`
	// Empty registers a mapping without advertising it in the room directory.
	Discovery string            `yaml:"discovery,omitempty" json:"discovery,omitempty"`
	Minecraft MinecraftMetadata `yaml:"minecraft,omitempty" json:"minecraft,omitzero"`
}

// Consume 声明本机要使用的服务：id 对应某台设备 provide 的映射（id 在房间内
// 唯一，提供者由信令配对得出），expose 是本机的监听地址。
type Consume struct {
	ID     string   `yaml:"id" json:"id"`
	Expose HostPort `yaml:"expose" json:"expose"`
}

// ServiceEndpoint 形如 tcp://127.0.0.1:22，必须显式写出协议。
type ServiceEndpoint struct {
	Protocol string `json:"protocol"`
	Addr     string `json:"addr"`
	Port     int    `json:"port"`
}

func (e *ServiceEndpoint) UnmarshalYAML(node *yaml.Node) error {
	var text string
	if err := node.Decode(&text); err != nil {
		return errors.New("service 必须写成 protocol://host:port 形式，例如 tcp://127.0.0.1:22")
	}
	protocol, addrPort, ok := strings.Cut(strings.TrimSpace(text), "://")
	if !ok || addrPort == "" {
		return fmt.Errorf("service %q 不是合法的 protocol://host:port 形式", text)
	}
	protocol = strings.ToLower(protocol)
	if protocol != "tcp" && protocol != "udp" {
		return fmt.Errorf("service %q 的协议 %q 只支持 tcp 或 udp", text, protocol)
	}
	addr, portText, err := net.SplitHostPort(addrPort)
	if err != nil {
		return fmt.Errorf("service %q 缺少端口（IPv6 地址要写成 [::1]:22 形式）", text)
	}
	port, err := strconv.Atoi(portText)
	if err != nil || port < 1 || port > 65535 {
		return fmt.Errorf("service %q 的端口 %q 无效", text, portText)
	}
	if addr == "" {
		return fmt.Errorf("service %q 缺少地址", text)
	}
	e.Protocol, e.Addr, e.Port = protocol, addr, port
	return nil
}

// HostPort 形如 127.0.0.1:22，IPv6 写成 [::1]:22。
type HostPort struct {
	Addr string `json:"addr"`
	Port int    `json:"port"`
}

func (e *HostPort) UnmarshalYAML(node *yaml.Node) error {
	var text string
	if err := node.Decode(&text); err != nil {
		return errors.New("地址必须写成 host:port 形式")
	}
	addr, portText, err := net.SplitHostPort(strings.TrimSpace(text))
	if err != nil {
		return fmt.Errorf("%q 不是合法的 host:port 形式（IPv6 地址要写成 [::1]:22 形式）", text)
	}
	port, err := strconv.Atoi(portText)
	if err != nil || port < 1 || port > 65535 {
		return fmt.Errorf("%q 的端口 %q 无效", text, portText)
	}
	if addr == "" {
		return fmt.Errorf("%q 缺少地址", text)
	}
	e.Addr, e.Port = addr, port
	return nil
}

type configFields Config

type configDocument struct {
	configFields       `yaml:",inline"`
	Server             ServerSettings `yaml:"server"`
	Room               yaml.Node      `yaml:"room"`
	LegacyServerURL    string         `yaml:"server_url"`
	LegacyServerPass   string         `yaml:"password"`
	LegacyRoomPassword string         `yaml:"token"`
}

type runtimeConfigDocument struct {
	configFields `yaml:",inline"`
	ServerURL    string `yaml:"server_url"`
	Room         string `yaml:"room"`
	Token        string `yaml:"token"`
	Password     string `yaml:"password"`
}

// parseDocument strictly decodes one YAML/JSON document and rejects unknown fields.
func parseDocument(data []byte, target any) error {
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	decoder.KnownFields(true)
	if err := decoder.Decode(target); err != nil {
		return err
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return errors.New("配置必须只包含一个 YAML/JSON 文档")
	}
	return nil
}

func completeConfig(cfg Config) Config {
	// join 消息里 provide/consume 必须以数组出现（空列表也要发 []），
	// 否则信令服务器会把缺字段当成非法 join 拒掉。
	if cfg.Provide == nil {
		cfg.Provide = []Provide{}
	}
	if cfg.Consume == nil {
		cfg.Consume = []Consume{}
	}
	if cfg.SessionTimeout == 0 {
		cfg.SessionTimeout = defaultSessionTimeout
	}
	return cfg.normalized()
}

// ParseConfig parses a portable CLI document. Signaling credentials live in
// server; room identity and its password live in room. Legacy top-level identity
// fields remain readable so existing config files can be re-exported in this shape.
func ParseConfig(data []byte) (Config, error) {
	var doc configDocument
	if err := parseDocument(data, &doc); err != nil {
		return Config{}, err
	}
	var room RoomSettings
	switch doc.Room.Kind {
	case 0, yaml.ScalarNode:
		if doc.Room.Kind == yaml.ScalarNode {
			if err := doc.Room.Decode(&room.Name); err != nil {
				return Config{}, errors.New("room 必须是对象")
			}
		}
	case yaml.MappingNode:
		for i := 0; i+1 < len(doc.Room.Content); i += 2 {
			key := doc.Room.Content[i].Value
			if key != "name" && key != "password" {
				return Config{}, fmt.Errorf("line %d: field room.%s not found", doc.Room.Content[i].Line, key)
			}
		}
		if err := doc.Room.Decode(&room); err != nil {
			return Config{}, err
		}
	default:
		return Config{}, errors.New("room 必须是对象或旧格式的房间名")
	}
	if doc.Server.URL != "" && doc.LegacyServerURL != "" || doc.Server.Password != "" && doc.LegacyServerPass != "" || room.Password != "" && doc.LegacyRoomPassword != "" {
		return Config{}, errors.New("新旧 server/room 配置字段不能同时填写")
	}
	cfg := Config(doc.configFields)
	cfg.ServerURL = doc.Server.URL
	if cfg.ServerURL == "" {
		cfg.ServerURL = doc.LegacyServerURL
	}
	cfg.Password = doc.Server.Password
	if cfg.Password == "" {
		cfg.Password = doc.LegacyServerPass
	}
	cfg.Room = room.Name
	cfg.Token = room.Password
	if cfg.Token == "" {
		cfg.Token = doc.LegacyRoomPassword
	}
	return completeConfig(cfg), nil
}

// ParseRuntimeConfig parses the existing versioned host request config shape.
// It is intentionally separate from ParseConfig, which is the user-facing CLI format.
func ParseRuntimeConfig(data []byte) (Config, error) {
	var doc runtimeConfigDocument
	if err := parseDocument(data, &doc); err != nil {
		return Config{}, err
	}
	cfg := Config(doc.configFields)
	cfg.ServerURL = doc.ServerURL
	cfg.Room = doc.Room
	cfg.Password = doc.Password
	cfg.Token = doc.Token
	return completeConfig(cfg), nil
}

// validate 检查跨字段的约束。单字段的格式（protocol://host:port、host:port、
// 端口范围）已在 YAML 反序列化时由自定义 UnmarshalYAML 把关并带出出错行号。
func (cfg Config) Validate() error {
	cfg = cfg.normalized()
	if cfg.Voice.Group != "" && (len(cfg.Voice.Group) != 64 || strings.Trim(cfg.Voice.Group, "0123456789abcdef") != "") {
		return errors.New("voice.group 必须是 64 位小写十六进制世界标识")
	}
	if cfg.Voice.Server != "" && (cfg.Voice.Group == "" || len(cfg.Voice.Server) > 128 || strings.Trim(cfg.Voice.Server, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789._-") != "") {
		return errors.New("voice.server 必须是世界语音组内的有效设备名")
	}
	if cfg.Voice.ForwardOnly && (cfg.Voice.Server == "" || cfg.Voice.Server != cfg.DeviceName) {
		return errors.New("voice.forward_only 仅供世界语音服务器使用")
	}
	if err := cfg.validateTransport(); err != nil {
		return err
	}
	if cfg.SessionTimeout < 0 {
		return errors.New("session_timeout 必须为正时长，例如 10m")
	}
	if cfg.Room == "" || cfg.Token == "" || cfg.Password == "" || cfg.DeviceName == "" {
		return errors.New("server.password、room.name、room.password 和 device_name 都是必填项")
	}
	if len(cfg.Room) > 128 || !utf8.ValidString(cfg.Room) {
		return errors.New("room.name 需要有效 UTF-8，最多 128 字节")
	}
	if !validDeviceName(cfg.DeviceName) {
		return errors.New("device_name 只接受字母、数字、点、下划线或连字符，最多 128 字节")
	}
	for _, value := range cfg.CandidateAddresses {
		ip := net.ParseIP(strings.TrimSpace(value))
		if ip == nil || !isPublicIPv6(ip) {
			return fmt.Errorf("候选地址 %q 需要公网 IPv6 字面地址", value)
		}
	}
	provided := make(map[string]bool, len(cfg.Provide))
	for _, p := range cfg.Provide {
		if !validMappingID(p.ID) {
			return errors.New("provide.id 需要 1–64 字节有效 UTF-8，不能包含空白或控制字符")
		}
		if provided[p.ID] {
			return fmt.Errorf("provide 中存在重复 id %q", p.ID)
		}
		provided[p.ID] = true
		if p.Service.Protocol != "tcp" && p.Service.Protocol != "udp" {
			return fmt.Errorf("provide %q 的协议只支持 tcp 或 udp", p.ID)
		}
		if p.Service.Addr == "" || len(p.Service.Addr) > 255 || !utf8.ValidString(p.Service.Addr) || p.Service.Port < 1 || p.Service.Port > 65535 {
			return fmt.Errorf("provide %q 的服务地址或端口无效", p.ID)
		}
		if p.Discovery != "" && (p.Discovery != "minecraft" || p.Service.Protocol != "tcp") {
			return fmt.Errorf("provide %q 的 discovery 仅支持 TCP 服务的 minecraft 标识", p.ID)
		}
		if !validMinecraftMetadata(p.Minecraft, p.Discovery) {
			return fmt.Errorf("provide %q 的 minecraft 世界信息无效", p.ID)
		}
	}
	consumed := make(map[string]bool, len(cfg.Consume))
	for _, c := range cfg.Consume {
		if !validMappingID(c.ID) {
			return errors.New("consume.id 需要 1–64 字节有效 UTF-8，不能包含空白或控制字符")
		}
		if consumed[c.ID] {
			return fmt.Errorf("consume 中存在重复 id %q", c.ID)
		}
		consumed[c.ID] = true
		if c.Expose.Port < 1 || c.Expose.Port > 65535 {
			return fmt.Errorf("consume %q 的端口无效", c.ID)
		}
		// expose.addr 必须是字面 IP：解析失败会退化成 nil，
		// 而 nil 会让监听器绑到所有接口，把本该只监听 127.0.0.1 的服务暴露出去。
		if net.ParseIP(c.Expose.Addr) == nil {
			return fmt.Errorf("consume %q 的 expose %q 不是合法 IP 地址（需要写字面地址，例如 0.0.0.0 或 127.0.0.1）", c.ID, c.Expose.Addr)
		}
		if provided[c.ID] {
			return fmt.Errorf("id %q 不能同时出现在 provide 和 consume 里：同一设备对同一映射只能扮演一个角色", c.ID)
		}
	}
	return nil
}

func validMappingID(value string) bool {
	return value != "" && len(value) <= 64 && utf8.ValidString(value) && strings.IndexFunc(value, func(r rune) bool {
		return unicode.IsSpace(r) || unicode.IsControl(r) || r == '\ufeff'
	}) < 0
}

func (cfg Config) normalized() Config {
	cfg.normalizeTransport()
	cfg.Relay.Order = slices.Clone(cfg.Relay.Order)
	cfg.CandidateInterfaces = append([]string(nil), cfg.CandidateInterfaces...)
	cfg.CandidateAddresses = append([]string(nil), cfg.CandidateAddresses...)
	cfg.Provide = append([]Provide{}, cfg.Provide...)
	cfg.Consume = append([]Consume{}, cfg.Consume...)
	if cfg.SessionTimeout == 0 {
		cfg.SessionTimeout = defaultSessionTimeout
	}
	return cfg
}

// Normalized returns a detached effective configuration with migration defaults.
func (cfg Config) Normalized() Config { return cfg.normalized() }
