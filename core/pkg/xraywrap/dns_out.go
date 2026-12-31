package xraywrap

import (
	"context"
	"encoding/binary"

	"github.com/xtls/xray-core/common"
	"github.com/xtls/xray-core/common/buf"
	xnet "github.com/xtls/xray-core/common/net"
	dns_proto "github.com/xtls/xray-core/common/protocol/dns"
	"github.com/xtls/xray-core/common/session"
	"github.com/xtls/xray-core/features/outbound"
	"github.com/xtls/xray-core/transport"
	"golang.org/x/net/dns/dnsmessage"
)

const dnsOutTag = "dns-out"

// dnsOutHandler refuses HTTPS and SVCB questions at once: their answers enable
// ECH, which hides names from the domain rules. Xray's blockTypes never answers.
type dnsOutHandler struct {
	outbound.Handler
}

func wrapDNSOut(om outbound.Manager) error {
	h := om.GetHandler(dnsOutTag)
	if h == nil {
		return nil
	}
	if err := om.RemoveHandler(context.Background(), dnsOutTag); err != nil {
		return err
	}
	return om.AddHandler(context.Background(), dnsOutHandler{h})
}

func (h dnsOutHandler) Dispatch(ctx context.Context, link *transport.Link) {
	r := &dnsQuestionReader{src: link.Reader}
	if obs := session.OutboundsFromContext(ctx); len(obs) > 0 && obs[len(obs)-1].Target.Network == xnet.Network_TCP {
		r.tcp = true
		r.questions = dns_proto.NewTCPReader(link.Reader)
		r.answers = &dns_proto.TCPWriter{Writer: link.Writer}
	} else {
		r.questions = &dns_proto.UDPReader{Reader: link.Reader}
		r.answers = &dns_proto.UDPWriter{Writer: link.Writer}
	}
	h.Handler.Dispatch(ctx, &transport.Link{Reader: r, Writer: link.Writer})
}

type dnsQuestionReader struct {
	src       buf.Reader
	tcp       bool
	questions dns_proto.MessageReader
	answers   dns_proto.MessageWriter
}

func (r *dnsQuestionReader) ReadMultiBuffer() (buf.MultiBuffer, error) {
	for {
		b, err := r.questions.ReadMessage()
		if err != nil {
			return nil, err
		}
		refusal, refused := refuseServiceBinding(b.Bytes())
		if !refused {
			if !r.tcp {
				return buf.MultiBuffer{b}, nil
			}
			size := buf.New()
			binary.BigEndian.PutUint16(size.Extend(2), uint16(b.Len()))
			return buf.MultiBuffer{size, b}, nil
		}
		b.Release()
		if refusal == nil {
			continue
		}
		if err := r.answers.WriteMessage(refusal); err != nil {
			return nil, err
		}
	}
}

func (r *dnsQuestionReader) Interrupt() {
	common.Interrupt(r.src)
}

func refuseServiceBinding(question []byte) (refusal *buf.Buffer, refused bool) {
	const typeSVCB, typeHTTPS = 64, 65
	var p dnsmessage.Parser
	header, err := p.Start(question)
	if err != nil {
		return nil, false
	}
	questions, err := p.AllQuestions()
	if err != nil {
		return nil, false
	}
	for _, q := range questions {
		refused = refused || q.Type == typeSVCB || q.Type == typeHTTPS
	}
	if !refused {
		return nil, false
	}
	refusal, _ = dns_proto.PackMessage(&dnsmessage.Message{
		Header: dnsmessage.Header{
			ID:                 header.ID,
			Response:           true,
			RecursionDesired:   header.RecursionDesired,
			RecursionAvailable: true,
			RCode:              dnsmessage.RCodeRefused,
		},
		Questions: questions,
	})
	return refusal, true
}
