package registry

import (
	"errors"
	"net/url"
	"slices"
)

var ErrInvalidWebhooks = errors.New("expected up to 16 distinct HTTP or HTTPS webhook URLs")

func validateWebhooks(urls []string) error {
	if len(urls) > 16 {
		return ErrInvalidWebhooks
	}
	for i, raw := range urls {
		u, err := url.Parse(raw)
		if err != nil || u.Hostname() == "" || (u.Scheme != "https" && u.Scheme != "http") || u.User != nil || u.Fragment != "" || slices.Contains(urls[:i], raw) {
			return ErrInvalidWebhooks
		}
	}
	return nil
}

func (s *Stream) WebhookURLs() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.webhooks)
}

func (s *Stream) setWebhooks(urls []string) error {
	if err := validateWebhooks(urls); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.webhooks = slices.Clone(urls)
	return nil
}

func (r *registryImpl) SetWebhooks(name string, urls []string) error {
	s, err := r.GetInternalStream(name)
	if err != nil {
		return err
	}
	if err := s.setWebhooks(urls); err != nil {
		return err
	}
	return r.savePersistent()
}
