package fetcher

import (
	"bufio"
	"bytes"
	"strings"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
	"github.com/emersion/go-message"
	"github.com/emersion/go-message/mail"
	"github.com/emersion/go-message/textproto"
	"github.com/floatpane/matcha/config"
)

var envelopeHeaderSection = &imap.FetchItemBodySection{
	Specifier:    imap.PartSpecifierHeader,
	HeaderFields: []string{"Date", "Subject", "From", "Sender", "Reply-To", "To", "Cc", "Bcc", "In-Reply-To", "Message-ID"},
	Peek:         true,
}

// fetchEnvelopes runs a FETCH that asks for ENVELOPE. Some servers (iCloud)
// send envelopes go-imap cannot parse, and go-imap then closes the
// connection (#1797). In that case *c is replaced by a new connection with
// mailbox selected, and the fetch is retried with the envelopes built from
// the message headers.
func fetchEnvelopes(c **imapclient.Client, account *config.Account, mailbox string, set imap.NumSet, opts *imap.FetchOptions) ([]*imapclient.FetchMessageBuffer, error) {
	msgs, err := (*c).Fetch(set, opts).Collect()
	if err == nil || (*c).State() != imap.ConnStateLogout {
		return msgs, err
	}

	nc, connErr := connect(account)
	if connErr != nil {
		return nil, err
	}
	_ = (*c).Close()
	*c = nc
	if _, err := nc.Select(mailbox, nil).Wait(); err != nil {
		return nil, err
	}

	fallback := *opts
	fallback.Envelope = false
	fallback.BodySection = append([]*imap.FetchItemBodySection{envelopeHeaderSection}, opts.BodySection...)
	msgs, err = nc.Fetch(set, &fallback).Collect()
	if err != nil {
		return nil, err
	}
	for _, msg := range msgs {
		msg.Envelope = envelopeFromHeader(msg.FindBodySection(envelopeHeaderSection))
	}
	return msgs, nil
}

// envelopeFromHeader builds an envelope from raw header fields, leaving out
// any field that does not parse.
func envelopeFromHeader(raw []byte) *imap.Envelope {
	th, _ := textproto.ReadHeader(bufio.NewReader(bytes.NewReader(raw)))
	h := mail.Header{Header: message.Header{Header: th}}

	env := &imap.Envelope{}
	env.Date, _ = h.Date()
	env.Subject, _ = h.Subject()
	env.From = headerAddresses(h, "From")
	env.Sender = headerAddresses(h, "Sender")
	env.ReplyTo = headerAddresses(h, "Reply-To")
	env.To = headerAddresses(h, "To")
	env.Cc = headerAddresses(h, "Cc")
	env.Bcc = headerAddresses(h, "Bcc")
	env.InReplyTo, _ = h.MsgIDList("In-Reply-To")
	var err error
	if env.MessageID, err = h.MessageID(); err != nil {
		// Keep IDs like <"a@"@example.com> (a quoted local part) for replies
		// and threading, even though they do not parse.
		env.MessageID = strings.Trim(strings.TrimSpace(h.Get("Message-Id")), "<>")
	}
	return env
}

func headerAddresses(h mail.Header, key string) []imap.Address {
	list, _ := h.AddressList(key)
	addrs := make([]imap.Address, 0, len(list))
	for _, a := range list {
		addr := imap.Address{Name: a.Name, Mailbox: a.Address}
		if i := strings.LastIndex(a.Address, "@"); i >= 0 {
			addr.Mailbox, addr.Host = a.Address[:i], a.Address[i+1:]
		}
		addrs = append(addrs, addr)
	}
	return addrs
}
