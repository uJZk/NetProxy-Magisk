package hotspot

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/netip"
	"strings"

	"golang.org/x/net/dns/dnsmessage"
)

const voiceDoHEndpoint = "https://223.5.5.5/dns-query"

var voiceDoHClient = &http.Client{
	Transport: &http.Transport{},
	CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
		return errors.New("DoH 不允许重定向")
	},
}

func resolveVoiceHost(ctx context.Context, host string) ([]netip.Addr, error) {
	return queryVoiceDoH(ctx, voiceDoHClient, voiceDoHEndpoint, host)
}

func queryVoiceDoH(ctx context.Context, client *http.Client, endpoint, host string) ([]netip.Addr, error) {
	name, err := dnsmessage.NewName(strings.TrimSuffix(host, ".") + ".")
	if err != nil {
		return nil, err
	}
	question := dnsmessage.Question{Name: name, Type: dnsmessage.TypeA, Class: dnsmessage.ClassINET}
	query := dnsmessage.Message{Header: dnsmessage.Header{RecursionDesired: true}, Questions: []dnsmessage.Question{question}}
	wire, err := query.Pack()
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(wire))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/dns-message")
	req.Header.Set("Accept", "application/dns-message")
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("DoH 请求失败: HTTP %d", resp.StatusCode)
	}
	contentType, _, err := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if err != nil || !strings.EqualFold(contentType, "application/dns-message") {
		return nil, errors.New("DoH 响应类型无效")
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 65536))
	if err != nil {
		return nil, err
	}
	if len(body) > 65535 {
		return nil, errors.New("DoH 响应过大")
	}
	var response dnsmessage.Message
	if err := response.Unpack(body); err != nil {
		return nil, err
	}
	if !response.Header.Response || response.Header.ID != query.Header.ID || response.Header.Truncated {
		return nil, errors.New("DoH DNS 响应头无效或已截断")
	}
	if response.Header.RCode != dnsmessage.RCodeSuccess {
		return nil, fmt.Errorf("DoH DNS 响应码=%s", response.Header.RCode)
	}
	if len(response.Questions) != 1 || response.Questions[0].Type != question.Type || response.Questions[0].Class != question.Class || !strings.EqualFold(response.Questions[0].Name.String(), question.Name.String()) {
		return nil, errors.New("DoH DNS 响应问题不匹配")
	}
	var addresses []netip.Addr
	for _, answer := range response.Answers {
		if record, ok := answer.Body.(*dnsmessage.AResource); ok && answer.Header.Class == dnsmessage.ClassINET {
			addresses = append(addresses, netip.AddrFrom4(record.A))
		}
	}
	if len(addresses) == 0 {
		return nil, errors.New("DoH 未返回 IPv4 地址")
	}
	return addresses, nil
}
