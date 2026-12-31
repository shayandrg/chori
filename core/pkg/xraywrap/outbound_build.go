package xraywrap

import (
	"bytes"
	"fmt"

	"github.com/xtls/xray-core/app/proxyman"
	"github.com/xtls/xray-core/common/serial"
	"github.com/xtls/xray-core/core"
	"github.com/xtls/xray-core/infra/conf"
	confserial "github.com/xtls/xray-core/infra/conf/serial"
	"github.com/xtls/xray-core/transport/internet/tls"
)

// BuildOutbound builds ob. Xray's config builder refuses allowInsecure, but its
// TLS client still obeys it, so the flag is set on the built config instead.
func BuildOutbound(ob *conf.OutboundDetourConfig) (*core.OutboundHandlerConfig, error) {
	if ob.StreamSetting == nil || ob.StreamSetting.TLSSettings == nil || !ob.StreamSetting.TLSSettings.AllowInsecure {
		return ob.Build()
	}
	// Probes share ob, so it must stay as it is.
	cp, stream, tlsSettings := *ob, *ob.StreamSetting, *ob.StreamSetting.TLSSettings
	tlsSettings.AllowInsecure = false
	stream.TLSSettings = &tlsSettings
	cp.StreamSetting = &stream
	built, err := cp.Build()
	if err != nil {
		return nil, err
	}

	msg, err := built.SenderSettings.GetInstance()
	if err != nil {
		return nil, err
	}
	sender, ok := msg.(*proxyman.SenderConfig)
	if !ok || sender.StreamSettings == nil {
		return nil, fmt.Errorf("unexpected sender settings %T", msg)
	}
	for i, raw := range sender.StreamSettings.SecuritySettings {
		security, err := raw.GetInstance()
		if err != nil {
			return nil, err
		}
		if cfg, ok := security.(*tls.Config); ok {
			cfg.AllowInsecure = true
			sender.StreamSettings.SecuritySettings[i] = serial.ToTypedMessage(cfg)
		}
	}
	built.SenderSettings = serial.ToTypedMessage(sender)
	return built, nil
}

// LoadConfig is core.LoadConfig("json", ...) with BuildOutbound for the outbounds.
func LoadConfig(raw []byte) (*core.Config, error) {
	parsed, err := confserial.DecodeJSONConfig(bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	outbounds := parsed.OutboundConfigs
	parsed.OutboundConfigs = nil
	cfg, err := parsed.Build()
	if err != nil {
		return nil, err
	}
	for i := range outbounds {
		built, err := BuildOutbound(&outbounds[i])
		if err != nil {
			return nil, fmt.Errorf("build outbound %q: %w", outbounds[i].Tag, err)
		}
		cfg.Outbound = append(cfg.Outbound, built)
	}
	return cfg, nil
}
