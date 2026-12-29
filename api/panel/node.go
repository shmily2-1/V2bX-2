package panel

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"reflect"
	"strconv"
	"strings"
	"time"

	"encoding/json"

	"github.com/shmily2-1/V2bX-2/common/porthop"
)

// Security type
const (
	None    = 0
	Tls     = 1
	Reality = 2
)

type NodeInfo struct {
	Id           int
	Type         string
	Security     int
	PushInterval time.Duration
	PullInterval time.Duration
	RawDNS       RawDNS
	Rules        Rules

	// origin
	VAllss      *VAllssNode
	Shadowsocks *ShadowsocksNode
	Trojan      *TrojanNode
	Tuic        *TuicNode
	AnyTls      *AnyTlsNode
	Hysteria    *HysteriaNode
	Hysteria2   *Hysteria2Node
	Tsubasa     *TsubasaNode
	HTTP        *HTTPNode
	Masque      *MasqueNode
	Common      *CommonNode
}

type CommonNode struct {
	TrafficBatch bool        `json:"traffic_batch"`
	Host         string      `json:"host"`
	ServerPort   int         `json:"server_port"`
	ServerName   string      `json:"server_name"`
	Routes       []Route     `json:"routes"`
	BaseConfig   *BaseConfig `json:"base_config"`
}

type HTTPNode struct {
	CommonNode
	Tls int `json:"tls"`
}

type MasqueNode struct {
	CommonNode
	Address []string `json:"address"`
	MTU     uint32   `json:"mtu"`
	Path    string   `json:"path"`
	Host    string   `json:"masque_host"`
}

type Route struct {
	Id          int         `json:"id"`
	Match       interface{} `json:"match"`
	Action      string      `json:"action"`
	ActionValue string      `json:"action_value"`
}
type BaseConfig struct {
	PushInterval any `json:"push_interval"`
	PullInterval any `json:"pull_interval"`
}

// VAllssNode is vmess and vless node info
type VAllssNode struct {
	CommonNode
	Tls                 int             `json:"tls"`
	TlsSettings         TlsSettings     `json:"tls_settings"`
	TlsSettingsBack     *TlsSettings    `json:"tlsSettings"`
	Network             string          `json:"network"`
	NetworkSettings     json.RawMessage `json:"network_settings"`
	NetworkSettingsBack json.RawMessage `json:"networkSettings"`
	Encryption          string          `json:"encryption"`
	EncryptionSettings  EncSettings     `json:"encryption_settings"`
	ServerName          string          `json:"server_name"`

	// vless only
	Flow          string        `json:"flow"`
	RealityConfig RealityConfig `json:"-"`
}

type TlsSettings struct {
	ServerName  string   `json:"server_name"`
	ServerNames []string `json:"server_names,omitempty"`
	Dest        string   `json:"dest"`
	ServerPort  string   `json:"server_port"`
	ShortId     string   `json:"short_id"`
	ShortIds    []string `json:"short_ids,omitempty"`
	PrivateKey  string   `json:"private_key"`
	Mldsa65Seed string   `json:"mldsa65Seed"`
	Xver        uint64   `json:"xver,string"`
}

type EncSettings struct {
	Mode          string `json:"mode"`
	Ticket        string `json:"ticket"`
	ServerPadding string `json:"server_padding"`
	PrivateKey    string `json:"private_key"`
}

type RealityConfig struct {
	Xver         uint64 `json:"Xver"`
	MinClientVer string `json:"MinClientVer"`
	MaxClientVer string `json:"MaxClientVer"`
	MaxTimeDiff  string `json:"MaxTimeDiff"`
}

type ShadowsocksNode struct {
	CommonNode
	Cipher    string `json:"cipher"`
	ServerKey string `json:"server_key"`
}

type TrojanNode struct {
	CommonNode
	Network         string          `json:"network"`
	NetworkSettings json.RawMessage `json:"networkSettings"`
}

type TuicNode struct {
	CommonNode
	CongestionControl string `json:"congestion_control"`
	ZeroRTTHandshake  bool   `json:"zero_rtt_handshake"`
}

type AnyTlsNode struct {
	CommonNode
	PaddingScheme []string `json:"padding_scheme,omitempty"`
}

type HysteriaNode struct {
	CommonNode
	Version  int    `json:"version"`
	UpMbps   int    `json:"up_mbps"`
	DownMbps int    `json:"down_mbps"`
	Obfs     string `json:"obfs"`
}

type Hysteria2Node struct {
	CommonNode
	Version                 int             `json:"version"`
	Ports                   string          `json:"ports"`
	HopInterval             int             `json:"hop_interval"` // Client-side seconds; the server does not hop.
	Ignore_Client_Bandwidth bool            `json:"ignore_client_bandwidth"`
	UpMbps                  int             `json:"up_mbps"`
	DownMbps                int             `json:"down_mbps"`
	ObfsType                string          `json:"obfs"`
	ObfsPassword            string          `json:"obfs-password"`
	ObfsMode                string          `json:"obfs-mode"`
	ObfsMinPacketSize       int             `json:"obfs-min-packet-size"`
	ObfsMaxPacketSize       int             `json:"obfs-max-packet-size"`
	QUIC                    json.RawMessage `json:"quic"`
	QUICInitialPacketSize   int             `json:"quic_initial_packet_size"`
	QUICDisablePathMTU      bool            `json:"quic_disable_path_mtu_discovery"`
	UDPIDLETimeout          int             `json:"udp_idle_timeout"`
	Masquerade              json.RawMessage `json:"masquerade"`
}

type RawDNS struct {
	DNSMap  map[string]map[string]interface{}
	DNSJson []byte
}

// TsubasaNode carries the panel's tsubasa protocol settings. Users are
// streams-only peers keyed by UUID; there is no TLS certificate stage.
type TsubasaNode struct {
	CommonNode
	Transport  string  `json:"transport"`  // udp / faketcp / auto
	Masquerade string  `json:"masquerade"` // quic / tls / obfs-tls / none
	Ports      string  `json:"ports"`      // optional FIRST-LAST listening range (max 64 ports)
	SNI        string  `json:"sni"`
	LookTarget string  `json:"look_target"`
	FEC        bool    `json:"fec"`
	FECTarget  float64 `json:"fec_target"`
}

type Rules struct {
	Regexp   []string
	Protocol []string
}

func (c *Client) GetNodeInfo() (node *NodeInfo, err error) {
	const path = "/api/v1/server/UniProxy/config"
	r, err := c.client.
		R().
		SetHeader("If-None-Match", c.nodeEtag).
		ForceContentType("application/json").
		Get(path)

	if err != nil {
		return nil, fmt.Errorf("get node config: %w", err)
	}
	if r == nil {
		return nil, fmt.Errorf("received nil response")
	}
	if r.StatusCode() == 304 {
		return nil, nil
	}
	if err = c.checkResponse(r, path, err); err != nil {
		return nil, err
	}
	hash := sha256.Sum256(r.Body())
	newBodyHash := hex.EncodeToString(hash[:])
	if c.responseBodyHash == newBodyHash {
		return nil, nil
	}

	if r != nil {
		defer func() {
			if r.RawBody() != nil {
				r.RawBody().Close()
			}
		}()
	} else {
		return nil, fmt.Errorf("received nil response")
	}
	node = &NodeInfo{
		Id:   c.NodeId,
		Type: c.NodeType,
		RawDNS: RawDNS{
			DNSMap:  make(map[string]map[string]interface{}),
			DNSJson: []byte(""),
		},
	}
	// parse protocol params
	var cm *CommonNode
	switch c.NodeType {
	case "http", "mixed":
		rsp := &HTTPNode{}
		if err = json.Unmarshal(r.Body(), rsp); err != nil {
			return nil, fmt.Errorf("decode HTTP parameters: %w", err)
		}
		node.HTTP, cm, node.Security = rsp, &rsp.CommonNode, rsp.Tls
	case "masque":
		rsp := &MasqueNode{}
		if err = json.Unmarshal(r.Body(), rsp); err != nil {
			return nil, fmt.Errorf("decode MASQUE parameters: %w", err)
		}
		node.Masque, cm, node.Security = rsp, &rsp.CommonNode, Tls
	case "tsubasa":
		rsp := &TsubasaNode{}
		if err = json.Unmarshal(r.Body(), rsp); err != nil {
			return nil, fmt.Errorf("decode tsubasa parameters: %w", err)
		}
		node.Tsubasa, cm, node.Security = rsp, &rsp.CommonNode, None
	case "vmess", "vless":
		rsp := &VAllssNode{}
		err = json.Unmarshal(r.Body(), rsp)
		if err != nil {
			return nil, fmt.Errorf("decode v2ray params error: %s", err)
		}
		if len(rsp.NetworkSettingsBack) > 0 {
			rsp.NetworkSettings = rsp.NetworkSettingsBack
			rsp.NetworkSettingsBack = nil
		}
		if rsp.TlsSettingsBack != nil {
			rsp.TlsSettings = *rsp.TlsSettingsBack
			rsp.TlsSettingsBack = nil
		}
		cm = &rsp.CommonNode
		node.VAllss = rsp
		node.Security = node.VAllss.Tls
	case "shadowsocks":
		rsp := &ShadowsocksNode{}
		err = json.Unmarshal(r.Body(), rsp)
		if err != nil {
			return nil, fmt.Errorf("decode shadowsocks params error: %s", err)
		}
		cm = &rsp.CommonNode
		node.Shadowsocks = rsp
		node.Security = None
	case "trojan":
		rsp := &TrojanNode{}
		err = json.Unmarshal(r.Body(), rsp)
		if err != nil {
			return nil, fmt.Errorf("decode trojan params error: %s", err)
		}
		cm = &rsp.CommonNode
		node.Trojan = rsp
		node.Security = Tls
	case "tuic":
		rsp := &TuicNode{}
		err = json.Unmarshal(r.Body(), rsp)
		if err != nil {
			return nil, fmt.Errorf("decode tuic params error: %s", err)
		}
		cm = &rsp.CommonNode
		node.Tuic = rsp
		node.Security = Tls
	case "anytls":
		rsp := &AnyTlsNode{}
		err = json.Unmarshal(r.Body(), rsp)
		if err != nil {
			return nil, fmt.Errorf("decode anytls params error: %s", err)
		}
		cm = &rsp.CommonNode
		node.AnyTls = rsp
		node.Security = Tls
	case "hysteria", "hysteria2":
		rsp := &Hysteria2Node{}
		err = json.Unmarshal(r.Body(), rsp)
		if err != nil {
			return nil, fmt.Errorf("decode hysteria2 params error: %s", err)
		}
		if rsp.Version < 0 || rsp.Version > 2 || (c.NodeType == "hysteria2" && rsp.Version == 1) {
			return nil, fmt.Errorf("incompatible hysteria version %d for node_type=%s", rsp.Version, c.NodeType)
		}
		if c.NodeType == "hysteria2" || rsp.Version == 2 {
			if _, err = porthop.Parse(rsp.Ports); err != nil {
				return nil, err
			}
			if rsp.HopInterval < 0 || (rsp.HopInterval > 0 && rsp.HopInterval < 5) {
				return nil, fmt.Errorf("hop_interval must be 0 (client default) or at least 5 seconds")
			}
			node.Type = "hysteria2" // Keep the HTTP query's node_type unchanged for Xboard.
			node.Hysteria2 = rsp
			cm = &rsp.CommonNode
		} else {
			rsp1 := &HysteriaNode{}
			if err = json.Unmarshal(r.Body(), rsp1); err != nil {
				return nil, err
			}
			node.Hysteria = rsp1
			cm = &rsp1.CommonNode
		}
		node.Security = Tls
	default:
		return nil, fmt.Errorf("unsupported node_type=%s", c.NodeType)
	}

	// parse rules and dns
	for i := range cm.Routes {
		var matchs []string
		if _, ok := cm.Routes[i].Match.(string); ok {
			matchs = strings.Split(cm.Routes[i].Match.(string), ",")
		} else if _, ok = cm.Routes[i].Match.([]string); ok {
			matchs = cm.Routes[i].Match.([]string)
		} else {
			temp := cm.Routes[i].Match.([]interface{})
			matchs = make([]string, len(temp))
			for i := range temp {
				matchs[i] = temp[i].(string)
			}
		}
		switch cm.Routes[i].Action {
		case "block":
			for _, v := range matchs {
				if strings.HasPrefix(v, "protocol:") {
					// protocol
					node.Rules.Protocol = append(node.Rules.Protocol, strings.TrimPrefix(v, "protocol:"))
				} else {
					// domain
					node.Rules.Regexp = append(node.Rules.Regexp, strings.TrimPrefix(v, "regexp:"))
				}
			}
		case "dns":
			var domains []string
			domains = append(domains, matchs...)
			if matchs[0] != "main" {
				node.RawDNS.DNSMap[strconv.Itoa(i)] = map[string]interface{}{
					"address": cm.Routes[i].ActionValue,
					"domains": domains,
				}
			} else {
				dns := []byte(strings.Join(matchs[1:], ""))
				node.RawDNS.DNSJson = dns
			}
		}
	}

	// set interval
	node.PushInterval, node.PullInterval = time.Minute, time.Minute
	if cm.BaseConfig != nil {
		node.PushInterval = intervalToTime(cm.BaseConfig.PushInterval)
		node.PullInterval = intervalToTime(cm.BaseConfig.PullInterval)
	}

	node.Common = cm
	// clear
	cm.Routes = nil
	cm.BaseConfig = nil
	// Invalid responses must not poison ETag/body caching and suppress retries.
	c.responseBodyHash = newBodyHash
	c.nodeEtag = r.Header().Get("ETag")

	return node, nil
}

func intervalToTime(i interface{}) time.Duration {
	if i == nil {
		return time.Minute
	}
	switch reflect.TypeOf(i).Kind() {
	case reflect.Int:
		return time.Duration(i.(int)) * time.Second
	case reflect.String:
		i, _ := strconv.Atoi(i.(string))
		return time.Duration(i) * time.Second
	case reflect.Float64:
		return time.Duration(i.(float64)) * time.Second
	default:
		return time.Duration(reflect.ValueOf(i).Int()) * time.Second
	}
}
