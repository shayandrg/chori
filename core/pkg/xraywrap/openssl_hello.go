package xraywrap

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	utls "github.com/refraction-networking/utls"
	"github.com/xtls/xray-core/common"
	"github.com/xtls/xray-core/common/buf"
	"github.com/xtls/xray-core/common/errors"
	"github.com/xtls/xray-core/common/net/cnc"
	"github.com/xtls/xray-core/features/outbound"
	"github.com/xtls/xray-core/infra/conf"
	"github.com/xtls/xray-core/transport"
	xtls "github.com/xtls/xray-core/transport/internet/tls"
	"github.com/xtls/xray-core/transport/pipe"

	"github.com/choriconnect/chori-core/pkg/model"
)

// opensslHandshakeTimeout is the limit Xray's WebSocket dialer has for the same step.
const opensslHandshakeTimeout = 8 * time.Second

// UsesOpenSSLHello reports whether the hop outbound does the TLS of this node,
// with an OpenSSL handshake. Xray itself can only imitate browsers.
func UsesOpenSSLHello(node model.ConfigNode) bool {
	return node.Fragment != nil &&
		node.Fragment.Hello == model.HelloOpenSSL &&
		strings.EqualFold(strings.TrimSpace(node.Fragment.Layer), "tls") &&
		canUseOpenSSLHello(node)
}

// canUseOpenSSLHello leaves out what needs ALPN h2 or Xray's own TLS connection.
func canUseOpenSSLHello(node model.ConfigNode) bool {
	if !strings.EqualFold(strings.TrimSpace(node.TLS), "tls") || node.Flow != "" {
		return false
	}
	switch strings.ToLower(strings.TrimSpace(node.Network)) {
	case "", "tcp", "raw", "ws", "websocket", "httpupgrade":
		return true
	}
	return false
}

// WrapFragmentHop adds the TLS work of a fragment route to its hop outbound.
// With UsesOpenSSLHello the main outbound has no TLS of its own, so a hop
// without this wrapper would send it in the clear.
func WrapFragmentHop(inner outbound.Handler, node model.ConfigNode) (outbound.Handler, error) {
	frag := node.Fragment
	if inner == nil || frag == nil || !strings.EqualFold(strings.TrimSpace(frag.Layer), "tls") {
		return inner, nil
	}
	split := WrapTLSRecordSplitHandler(inner, frag.TLSMode, TLSServerName(node))
	if !UsesOpenSSLHello(node) {
		return split, nil
	}
	cfg, err := buildTLSConfig(node)
	if err != nil {
		return nil, err
	}
	return &opensslHandler{Handler: split, tls: cfg}, nil
}

func buildTLSConfig(node model.ConfigNode) (*xtls.Config, error) {
	raw, err := json.Marshal(tlsSettings(node))
	if err != nil {
		return nil, fmt.Errorf("marshal tls settings: %w", err)
	}
	var settings conf.TLSConfig
	if err := json.Unmarshal(raw, &settings); err != nil {
		return nil, fmt.Errorf("decode tls settings: %w", err)
	}
	msg, err := settings.Build()
	if err != nil {
		return nil, fmt.Errorf("build tls settings: %w", err)
	}
	cfg, ok := msg.(*xtls.Config)
	if !ok {
		return nil, fmt.Errorf("unexpected tls settings %T", msg)
	}
	return cfg, nil
}

// opensslHandler does the TLS handshake for what passes through it. It embeds
// the interface so that it has no GetOutbound, which would skip Dispatch.
type opensslHandler struct {
	outbound.Handler
	tls *xtls.Config
}

func (h *opensslHandler) Dispatch(ctx context.Context, link *transport.Link) {
	opts := pipe.OptionsFromContext(ctx)
	upReader, upWriter := pipe.New(opts...)
	downReader, downWriter := pipe.New(opts...)
	go h.Handler.Dispatch(ctx, &transport.Link{Reader: upReader, Writer: downWriter})
	raw := cnc.NewConnection(
		cnc.ConnectionInputMulti(upWriter),
		cnc.ConnectionOutputMulti(downReader),
		cnc.ConnectionOnClose(common.ChainedClosable{upWriter, downWriter}),
	)

	// The same fields Xray hands to utls, so pinned certificates keep working.
	base := h.tls.GetTLSConfig()
	conn := utls.UClient(raw, &utls.Config{
		Rand:                  base.Rand,
		RootCAs:               base.RootCAs,
		ServerName:            base.ServerName,
		InsecureSkipVerify:    base.InsecureSkipVerify,
		VerifyPeerCertificate: base.VerifyPeerCertificate,
	}, utls.HelloCustom)
	defer conn.Close()

	err := conn.ApplyPreset(opensslHello())
	if err == nil {
		hsCtx, cancel := context.WithTimeout(ctx, opensslHandshakeTimeout)
		err = conn.HandshakeContext(hsCtx)
		cancel()
	}
	if err != nil {
		errors.LogWarningInner(ctx, err, "OpenSSL handshake for ", base.ServerName, " failed")
		_ = raw.Close()
		_ = common.Interrupt(link.Reader)
		_ = common.Interrupt(link.Writer)
		return
	}

	go func() {
		_ = buf.Copy(link.Reader, buf.NewWriter(conn))
		_ = conn.Close()
	}()
	_ = buf.Copy(buf.NewReader(conn), link.Writer)
	_ = common.Interrupt(link.Reader)
	_ = common.Close(link.Writer)
}

// opensslHello is what OpenSSL 3.0 sends with the defaults of Python's ssl
// module. A shorter cipher list or TLS 1.3 alone does not pass the same filters.
// Extensions keep state, so every connection needs its own.
func opensslHello() *utls.ClientHelloSpec {
	return &utls.ClientHelloSpec{
		CipherSuites: []uint16{
			0x1302, 0x1303, 0x1301,
			0xc02c, 0xc030, 0xc02b, 0xc02f, 0xcca9, 0xcca8,
			0xc024, 0xc028, 0xc023, 0xc027,
			0x009f, 0x009e, 0x006b, 0x0067, 0x00ff,
		},
		CompressionMethods: []uint8{0},
		Extensions: []utls.TLSExtension{
			&utls.SNIExtension{},
			&utls.SupportedPointsExtension{SupportedPoints: []uint8{0, 1, 2}},
			&utls.SupportedCurvesExtension{Curves: []utls.CurveID{
				utls.X25519, utls.CurveP256, 0x001e, utls.CurveP521, utls.CurveP384,
				0x0100, 0x0101, 0x0102, 0x0103, 0x0104,
			}},
			&utls.SessionTicketExtension{},
			&utls.GenericExtension{Id: 0x0016}, // encrypt-then-MAC
			&utls.ExtendedMasterSecretExtension{},
			&utls.SignatureAlgorithmsExtension{SupportedSignatureAlgorithms: []utls.SignatureScheme{
				0x0403, 0x0503, 0x0603, 0x0807, 0x0808, 0x0809, 0x080a, 0x080b,
				0x0804, 0x0805, 0x0806, 0x0401, 0x0501, 0x0601,
				0x0303, 0x0301, 0x0302, 0x0402, 0x0502, 0x0602,
			}},
			&utls.SupportedVersionsExtension{Versions: []uint16{utls.VersionTLS13, utls.VersionTLS12}},
			&utls.PSKKeyExchangeModesExtension{Modes: []uint8{utls.PskModeDHE}},
			&utls.KeyShareExtension{KeyShares: []utls.KeyShare{{Group: utls.X25519}}},
			&utls.UtlsPaddingExtension{GetPaddingLen: utls.BoringPaddingStyle},
		},
	}
}
