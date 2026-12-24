package xraywrap

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"

	"github.com/choriconnect/chori-core/pkg/model"
)

// BuildShareURI reconstructs a standard share URI from normalized ConfigNode fields.
// It intentionally avoids returning node.RawURI because scanners (such as CDN scan)
// mutate Address and Remark after parsing.
func BuildShareURI(node model.ConfigNode) (string, error) {
	if node.Address == "" || node.Port <= 0 || node.Port > 65535 {
		return "", fmt.Errorf("invalid node endpoint")
	}
	hostPort := net.JoinHostPort(node.Address, strconv.Itoa(node.Port))
	remark := strings.TrimSpace(node.Remark)
	if remark == "" {
		remark = hostPort
	}
	frag := "#" + url.PathEscape(remark)

	switch strings.ToLower(strings.TrimSpace(node.Protocol)) {
	case "vmess":
		netType := strings.ToLower(strings.TrimSpace(node.Network))
		if netType == "" || netType == "raw" {
			netType = "tcp"
		}
		scy := strings.TrimSpace(node.Security)
		if scy == "" {
			scy = "auto"
		}
		tlsVal := strings.ToLower(strings.TrimSpace(node.TLS))
		if tlsVal == "none" {
			tlsVal = ""
		}
		payload := map[string]interface{}{
			"v":    "2",
			"ps":   remark,
			"add":  node.Address,
			"port": strconv.Itoa(node.Port),
			"id":   node.UUID,
			"aid":  strconv.Itoa(node.AlterID),
			"scy":  scy,
			"net":  netType,
			"type": defaultStr(node.HeaderType, "none"),
			"host": node.Host,
			"path": node.Path,
			"tls":  tlsVal,
		}
		if node.SNI != "" {
			payload["sni"] = node.SNI
		}
		if node.ALPN != "" {
			payload["alpn"] = node.ALPN
		}
		if node.Fingerprint != "" {
			payload["fp"] = node.Fingerprint
		}
		if node.Insecure {
			payload["insecure"] = "1"
		}
		b, err := json.Marshal(payload)
		if err != nil {
			return "", err
		}
		return "vmess://" + base64.StdEncoding.EncodeToString(b), nil

	case "vless":
		q := make(url.Values)
		q.Set("encryption", defaultStr(node.Encryption, "none"))
		setIfNonEmpty(q, "flow", node.Flow)
		netType := strings.ToLower(strings.TrimSpace(node.Network))
		if netType == "raw" {
			netType = "tcp"
		}
		if netType == "splithttp" {
			netType = "xhttp"
		}
		setIfNonEmpty(q, "type", defaultStr(netType, "tcp"))
		setIfNonEmpty(q, "headerType", node.HeaderType)
		setIfNonEmpty(q, "host", node.Host)
		setIfNonEmpty(q, "path", node.Path)
		setIfNonEmpty(q, "security", strings.ToLower(strings.TrimSpace(node.TLS)))
		setIfNonEmpty(q, "sni", node.SNI)
		setIfNonEmpty(q, "alpn", node.ALPN)
		setIfNonEmpty(q, "fp", node.Fingerprint)
		setIfNonEmpty(q, "pbk", node.PublicKey)
		setIfNonEmpty(q, "sid", node.ShortID)
		setIfNonEmpty(q, "spx", node.SpiderX)
		setIfNonEmpty(q, "mode", node.Mode)
		setIfNonEmpty(q, "serviceName", node.ServiceName)
		setIfNonEmpty(q, "authority", node.Authority)
		setIfNonEmpty(q, "extra", node.Extra)
		if node.Insecure {
			q.Set("allowInsecure", "1")
		}
		query := encodeShareQuery(q)
		if fragParam := formatFragmentQueryParam(node.Fragment); fragParam != "" {
			query += "&fragment=" + fragParam
		}
		return "vless://" + url.PathEscape(node.UUID) + "@" + hostPort + "?" + query + frag, nil

	case "trojan":
		q := make(url.Values)
		netType := strings.ToLower(strings.TrimSpace(node.Network))
		if netType == "raw" {
			netType = "tcp"
		}
		if netType == "splithttp" {
			netType = "xhttp"
		}
		setIfNonEmpty(q, "type", defaultStr(netType, "tcp"))
		setIfNonEmpty(q, "headerType", node.HeaderType)
		setIfNonEmpty(q, "host", node.Host)
		setIfNonEmpty(q, "path", node.Path)
		setIfNonEmpty(q, "security", defaultStr(strings.ToLower(strings.TrimSpace(node.TLS)), "tls"))
		setIfNonEmpty(q, "sni", node.SNI)
		setIfNonEmpty(q, "alpn", node.ALPN)
		setIfNonEmpty(q, "fp", node.Fingerprint)
		setIfNonEmpty(q, "pbk", node.PublicKey)
		setIfNonEmpty(q, "sid", node.ShortID)
		setIfNonEmpty(q, "serviceName", node.ServiceName)
		setIfNonEmpty(q, "mode", node.Mode)
		if node.Insecure {
			q.Set("allowInsecure", "1")
		}
		return "trojan://" + url.PathEscape(node.Password) + "@" + hostPort + "?" + encodeShareQuery(q) + frag, nil

	case "shadowsocks":
		cred := base64.RawURLEncoding.EncodeToString([]byte(node.Method + ":" + node.Password))
		return "ss://" + cred + "@" + hostPort + frag, nil

	case "socks":
		if node.Username != "" || node.Password != "" {
			return "socks5://" + url.UserPassword(node.Username, node.Password).String() + "@" + hostPort + frag, nil
		}
		// v2rayN and v2rayNG do not know socks5://.
		return "socks://" + hostPort + frag, nil

	case "http":
		scheme := "http"
		if strings.EqualFold(node.TLS, "tls") {
			scheme = "https"
		}
		if node.Username != "" || node.Password != "" {
			return scheme + "://" + url.UserPassword(node.Username, node.Password).String() + "@" + hostPort + frag, nil
		}
		return scheme + "://" + hostPort + frag, nil

	case "hysteria":
		q := make(url.Values)
		setIfNonEmpty(q, "sni", node.SNI)
		setIfNonEmpty(q, "alpn", node.ALPN)
		if node.Insecure {
			q.Set("insecure", "1")
		}
		setIfNonEmpty(q, "pinSHA256", node.CertSHA256)
		if node.Opener == model.OpenerSTUN {
			fm, err := json.Marshal(stunOpener())
			if err != nil {
				return "", err
			}
			q.Set("fm", string(fm))
		}
		base := "hysteria2://" + url.PathEscape(node.Password) + "@" + hostPort
		if len(q) > 0 {
			base += "?" + encodeShareQuery(q)
		}
		return base + frag, nil

	default:
		return "", fmt.Errorf("unsupported protocol: %s", node.Protocol)
	}
}

// BuildExportXrayJSON builds a compact, client-compatible Xray JSON configuration
// (no TUN inbound, no OS sockMark/interface binding, no external geoip.dat dependency)
// suitable for Happ, v2rayNG, v2rayN, V2Box, and Hiddify.
func BuildExportXrayJSON(node model.ConfigNode, mainNode *model.ConfigNode, direct bool, dnsServer string, label string) (jsonStr string, remark string, note string, err error) {
	remark = strings.TrimSpace(label)
	if remark == "" {
		remark = strings.TrimSpace(node.Remark)
	}
	if remark == "" {
		remark = fmt.Sprintf("%s:%d", node.Address, node.Port)
	}
	if !strings.HasPrefix(strings.ToLower(remark), "chori - ") {
		remark = "chori - " + remark
	}

	dnsServer = SanitizeTunnelDNSServer(dnsServer)

	var outbounds []interface{}
	var notes []string

	if direct && node.Fragment != nil {
		fragCopy := *node.Fragment
		if strings.EqualFold(strings.TrimSpace(fragCopy.Layer), "tls") {
			fragCopy.Layer = "tcp"
			fragCopy.Packets = "tlshello"
			fragCopy.Length = "10-20"
			fragCopy.Interval = "1-3"
			notes = append(notes, "TLS record split is Chori-only; exported as Xray tlshello fragment.")
		}
		hopMap := BuildFragmentFreedomOutboundMap("hop", &fragCopy, 0, "")
		stripInternalSockopt(hopMap)
		proxyMap, bErr := buildClassicExportOutbound(node, "proxy", "hop")
		if bErr != nil {
			return "", "", "", fmt.Errorf("invalid fragment proxy node: %w", bErr)
		}
		outbounds = append(outbounds, proxyMap, hopMap)
	} else if direct {
		proxyMap, bErr := buildClassicExportOutbound(node, "proxy", "")
		if bErr != nil {
			return "", "", "", fmt.Errorf("invalid CDN node: %w", bErr)
		}
		outbounds = append(outbounds, proxyMap)
	} else {
		if mainNode == nil {
			return "", "", "", fmt.Errorf("missing exit config for bridge chain")
		}
		hopMap, bErr := buildClassicExportOutbound(node, "hop", "")
		if bErr != nil {
			return "", "", "", fmt.Errorf("invalid hop node: %w", bErr)
		}
		proxyMap, bErr := buildClassicExportOutbound(*mainNode, "proxy", "hop")
		if bErr != nil {
			return "", "", "", fmt.Errorf("invalid exit config: %w", bErr)
		}
		outbounds = append(outbounds, proxyMap, hopMap)
	}

	outbounds = append(outbounds,
		map[string]interface{}{"tag": "direct", "protocol": "freedom", "settings": map[string]interface{}{}},
		map[string]interface{}{"tag": "block", "protocol": "blackhole", "settings": map[string]interface{}{}},
	)

	cfg := map[string]interface{}{
		"remarks": remark,
		"log":     map[string]interface{}{"loglevel": "warning"},
		"dns": map[string]interface{}{
			"servers": []string{dnsServer, "8.8.8.8"},
		},
		"inbounds": []interface{}{
			map[string]interface{}{
				"tag":      "socks-in",
				"listen":   "127.0.0.1",
				"port":     10808,
				"protocol": "socks",
				"settings": map[string]interface{}{"auth": "noauth", "udp": true},
				"sniffing": map[string]interface{}{
					"enabled":      true,
					"destOverride": []string{"http", "tls"},
				},
			},
		},
		"outbounds": outbounds,
		"routing": map[string]interface{}{
			"domainStrategy": "AsIs",
			"rules":          []interface{}{},
		},
	}

	b, err := json.Marshal(cfg)
	if err != nil {
		return "", "", "", err
	}
	return string(b), remark, strings.Join(notes, " "), nil
}

// buildClassicExportOutbound emits classic Xray/V2Ray vnext/servers outbound JSON
// (compatible with V2Box, Happ, v2rayNG, v2rayN, Shadowrocket, and xray-core v26).
func buildClassicExportOutbound(node model.ConfigNode, tag string, dialerProxy string) (map[string]interface{}, error) {
	var settings map[string]interface{}
	protoName := strings.ToLower(strings.TrimSpace(node.Protocol))

	switch protoName {
	case "vmess":
		scy := defaultStr(node.Security, "auto")
		settings = map[string]interface{}{
			"vnext": []interface{}{
				map[string]interface{}{
					"address": node.Address,
					"port":    node.Port,
					"users": []interface{}{
						map[string]interface{}{
							"id":       node.UUID,
							"alterId":  node.AlterID,
							"security": scy,
						},
					},
				},
			},
		}
	case "vless":
		enc := defaultStr(node.Encryption, "none")
		if !isValidVLESSEncryption(enc) {
			return nil, fmt.Errorf("invalid vless encryption")
		}
		user := map[string]interface{}{
			"id":         node.UUID,
			"encryption": enc,
		}
		if node.Flow != "" {
			user["flow"] = node.Flow
		}
		settings = map[string]interface{}{
			"vnext": []interface{}{
				map[string]interface{}{
					"address": node.Address,
					"port":    node.Port,
					"users":   []interface{}{user},
				},
			},
		}
	case "trojan":
		settings = map[string]interface{}{
			"servers": []interface{}{
				map[string]interface{}{
					"address":  node.Address,
					"port":     node.Port,
					"password": node.Password,
				},
			},
		}
	case "shadowsocks":
		settings = map[string]interface{}{
			"servers": []interface{}{
				map[string]interface{}{
					"address":  node.Address,
					"port":     node.Port,
					"method":   node.Method,
					"password": node.Password,
				},
			},
		}
	case "socks", "http":
		srv := map[string]interface{}{
			"address": node.Address,
			"port":    node.Port,
		}
		if node.Username != "" || node.Password != "" {
			srv["users"] = []interface{}{
				map[string]interface{}{
					"user": node.Username,
					"pass": node.Password,
				},
			}
		}
		settings = map[string]interface{}{
			"servers": []interface{}{srv},
		}
	case "hysteria":
		settings = map[string]interface{}{
			"version": 2,
			"address": node.Address,
			"port":    node.Port,
		}
	default:
		return nil, fmt.Errorf("unsupported protocol: %s", node.Protocol)
	}

	netName := strings.ToLower(strings.TrimSpace(node.Network))
	switch netName {
	case "", "tcp", "raw":
		netName = "tcp"
	case "ws", "websocket":
		netName = "ws"
	case "xhttp", "splithttp":
		netName = "xhttp"
	case "grpc":
		netName = "grpc"
	case "httpupgrade":
		netName = "httpupgrade"
	case "kcp", "mkcp":
		netName = "kcp"
	case "hysteria":
		netName = "hysteria"
	case "h2", "h3", "http", "quic":
		return nil, fmt.Errorf("transport %s is removed in xray-core v26", netName)
	default:
		return nil, fmt.Errorf("unsupported transport: %s", netName)
	}

	stream := map[string]interface{}{
		"network": netName,
	}
	switch netName {
	case "tcp":
		if node.HeaderType == "http" {
			tcpCfg := map[string]interface{}{
				"header": map[string]interface{}{"type": "http"},
			}
			if node.Host != "" || node.Path != "" {
				req := map[string]interface{}{}
				if node.Path != "" {
					req["path"] = []string{node.Path}
				}
				if node.Host != "" {
					req["headers"] = map[string]interface{}{"Host": []string{node.Host}}
				}
				tcpCfg["header"].(map[string]interface{})["request"] = req
			}
			stream["tcpSettings"] = tcpCfg
		}
	case "ws":
		ws := map[string]interface{}{
			"path": defaultStr(node.Path, "/"),
		}
		if node.Host != "" {
			ws["headers"] = map[string]interface{}{"Host": node.Host}
		}
		stream["wsSettings"] = ws
	case "httpupgrade":
		hu := map[string]interface{}{
			"path": defaultStr(node.Path, "/"),
		}
		if node.Host != "" {
			hu["host"] = node.Host
		}
		stream["httpupgradeSettings"] = hu
	case "xhttp":
		xh := map[string]interface{}{
			"path": defaultStr(node.Path, "/"),
		}
		if node.Host != "" {
			xh["host"] = node.Host
		}
		if node.Mode != "" {
			xh["mode"] = node.Mode
		}
		stream["xhttpSettings"] = xh
	case "grpc":
		g := map[string]interface{}{
			"serviceName": defaultStr(node.ServiceName, node.Path),
			"multiMode":   node.Mode == "multi",
		}
		if node.Authority != "" {
			g["authority"] = node.Authority
		}
		stream["grpcSettings"] = g
	case "hysteria":
		stream["hysteriaSettings"] = map[string]interface{}{
			"version": 2,
			"auth":    node.Password,
		}
		if node.Opener == model.OpenerSTUN && dialerProxy == "" {
			stream["finalmask"] = stunOpener()
		}
	}

	sec := strings.ToLower(strings.TrimSpace(node.TLS))
	switch sec {
	case "tls":
		stream["security"] = "tls"
		tlsCfg := map[string]interface{}{
			"allowInsecure": node.Insecure,
		}
		if node.SNI != "" {
			tlsCfg["serverName"] = node.SNI
		} else if node.Address != "" && net.ParseIP(node.Address) == nil {
			tlsCfg["serverName"] = node.Address
		}
		if node.ALPN != "" {
			tlsCfg["alpn"] = splitTrim(node.ALPN)
		}
		if node.Fingerprint != "" {
			tlsCfg["fingerprint"] = node.Fingerprint
		}
		pinCertificate(tlsCfg, node)
		stream["tlsSettings"] = tlsCfg
	case "reality":
		stream["security"] = "reality"
		stream["realitySettings"] = map[string]interface{}{
			"serverName":  defaultStr(node.SNI, node.Address),
			"fingerprint": defaultStr(node.Fingerprint, "chrome"),
			"publicKey":   node.PublicKey,
			"shortId":     node.ShortID,
			"spiderX":     defaultStr(node.SpiderX, "/"),
		}
	}

	if dialerProxy != "" {
		stream["sockopt"] = map[string]interface{}{
			"dialerProxy": dialerProxy,
		}
	}

	return map[string]interface{}{
		"tag":            tag,
		"protocol":       protoName,
		"settings":       settings,
		"streamSettings": stream,
	}, nil
}

func stripInternalSockopt(ob map[string]interface{}) {
	ss, ok := ob["streamSettings"].(map[string]interface{})
	if !ok {
		return
	}
	so, ok := ss["sockopt"].(map[string]interface{})
	if !ok {
		return
	}
	delete(so, "mark")
	delete(so, "interface")
	delete(so, "domainStrategy")
}

func setIfNonEmpty(q url.Values, key, val string) {
	if trimmed := strings.TrimSpace(val); trimmed != "" {
		q.Set(key, trimmed)
	}
}

func formatFragmentQueryParam(frag *model.FragmentConfig) string {
	if frag == nil {
		return ""
	}
	if strings.EqualFold(strings.TrimSpace(frag.Layer), "tcp") {
		length := defaultStr(strings.TrimSpace(frag.Length), "10-20")
		interval := defaultStr(strings.TrimSpace(frag.Interval), "1-3")
		packets := defaultStr(strings.TrimSpace(frag.Packets), "tlshello")
		return length + "," + interval + "," + packets
	}
	return "10-20,1-3,tlshello"
}

func encodeShareQuery(q url.Values) string {
	return strings.ReplaceAll(q.Encode(), "+", "%20")
}
