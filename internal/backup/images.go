package backup

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"os"
	"strings"
	"time"

	"mail-tools/internal/lang"
	"mail-tools/internal/mailparse"
	"mail-tools/internal/publicnet"
	"mail-tools/internal/rules"
	"mail-tools/internal/search"
)

// Images on the internet that a mail refers to. Whoever loads one tells the sender that the address exists and the mail arrived, and a mail can
// name an address in the home network. So the backup loads none unless the owner has switched that on („Einstellungen › Programm“), and then
//
//   - none of spam or trash: by the folder on the server, the marks of the mail provider, and the rules, because a backup runs before the inbox
//     is sorted and spam still lies there;
//   - none from this computer or the home network (internal/publicnet).
//
// An image that is not loaded keeps its address in the .md. backup-images.json in the data folder is {"load":true}; without the file, or if it
// cannot be read, nothing is loaded.

// ImageFetcher loads an image.
type ImageFetcher func(ctx context.Context, url string) ([]byte, error)

// SpamCheck says of a mail that lies outside spam and trash whether it is spam all the same.
type SpamCheck func(*Message) bool

const (
	imageTimeout  = 20 * time.Second
	imageMaxBytes = 25 << 20
	imageWorkers  = 4
)

// ImagesFileName is the file of the data folder for Config.ImagesFile.
const ImagesFileName = "backup-images.json"

type imagesSetting struct {
	Load bool `json:"load"`
}

// LoadsImages: has the owner switched on that the backup loads images from the internet?
func (s *Service) LoadsImages() bool {
	var set imagesSetting
	b, err := os.ReadFile(s.c.ImagesFile)
	return err == nil && json.Unmarshal(b, &set) == nil && set.Load
}

// SetLoadsImages switches it. Off applies to a running backup at once, on from the next one.
func (s *Service) SetLoadsImages(on bool) error {
	return writeJSON(s.c.ImagesFile, imagesSetting{on})
}

// imagesFor: what loads the images of a run, nil if nothing does, and what tells spam in the inbox.
func (s *Service) imagesFor(account string, o AccountOptions) (ImageFetcher, SpamCheck) {
	if !s.LoadsImages() {
		return nil, nil
	}
	var spam SpamCheck
	if o.Spam != nil {
		var err error
		if spam, err = o.Spam(account); err != nil { // nobody can tell what is spam
			o.Events.log(lang.T("Bilder aus dem Internet werden nicht geladen: ") + err.Error())
			return nil, nil
		}
	}
	fetch := s.c.Images
	if fetch == nil {
		fetch = imagesOver(netip.AddrPort{})
	}
	return func(ctx context.Context, url string) ([]byte, error) {
		if !s.LoadsImages() { // switched off meanwhile
			return nil, fmt.Errorf("switched off")
		}
		return fetch(ctx, url)
	}, spam
}

// imagesOf is what loads the images of this mail; nil: nothing does.
func (o SaveOptions) imagesOf(m *Message) ImageFetcher {
	if o.Images == nil || !m.Mail.HasHTML || m.Aside || markedSpam(m.Mail.Headers) || o.Spam != nil && o.Spam(m) {
		return nil
	}
	return o.Images
}

// markedSpam: the mail provider calls the mail spam in its header, wherever it lies.
func markedSpam(h *mailparse.Headers) bool {
	starts := func(key string) bool {
		return strings.HasPrefix(strings.ToLower(strings.TrimSpace(h.String(key))), "yes")
	}
	return titleSpam(h) || starts("x-spam-flag") || starts("x-spam-status")
}

// SpamByRules asks the rules of an account as sorting the inbox does. A mail with a forged sender counts as spam, and so does one that cannot be read. judge, senders: of the account.
func SpamByRules(rs []*rules.Rule, judge *search.Judge, senders *search.Senders) SpamCheck {
	return func(m *Message) (spam bool) {
		defer func() {
			if recover() != nil {
				spam = true
			}
		}()
		end := mailparse.HeadEnd(m.Source)
		if end < 0 {
			end = len(m.Source)
		}
		msg, _, err := mailparse.HeadMessage(m.Source[:end])
		if err != nil {
			return true
		}
		msg.Origin = judge.RuleOrigin(m.Source[:end], msg)
		if msg.Origin == rules.OriginFailed { // forged: no rule may know it, sorting sets it aside
			return true
		}
		part := m.Source[:min(len(m.Source), end+mailparse.LinkFetchBytes)]
		body, err := mailparse.ReadBody(part, rules.BodyMaxChars, len(part) < len(m.Source))
		if err != nil {
			return true
		}
		msg.Body, msg.Links, msg.LinksCut = &body.Text, body.Links, body.LinksCut
		r, _ := senders.Classify(rs, msg, "INBOX")
		return r != nil && search.ToSpam(r)
	}
}

// imagesOver loads images from the internet. exempt is for the tests: the one address on this computer that may be reached (publicnet).
func imagesOver(exempt netip.AddrPort) ImageFetcher {
	// The address is checked for every connection, so also where an image redirects to
	client := &http.Client{Timeout: imageTimeout, Transport: &http.Transport{
		DialContext: publicnet.DialContext(imageTimeout, exempt), TLSHandshakeTimeout: imageTimeout, IdleConnTimeout: imageTimeout, MaxIdleConnsPerHost: imageWorkers}}
	return func(ctx context.Context, url string) ([]byte, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
		if err != nil {
			return nil, err
		}
		res, err := client.Do(req)
		if err != nil {
			return nil, err
		}
		defer res.Body.Close()
		if res.StatusCode < 200 || res.StatusCode > 299 {
			return nil, fmt.Errorf("HTTP %d", res.StatusCode)
		}
		b, err := io.ReadAll(io.LimitReader(res.Body, imageMaxBytes+1))
		if err != nil {
			return nil, err
		}
		if len(b) > imageMaxBytes {
			return nil, lang.Error("Bild zu groß")
		}
		return b, nil
	}
}
