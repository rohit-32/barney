package mail

import (
	"context"
	"net"
	"strings"
	"time"
)

var lookupTXT = func(ctx context.Context, host string) ([]string, error) {
	return net.DefaultResolver.LookupTXT(ctx, host)
}

// CheckDMARC reports whether the domain publishes a syntactically valid
// _dmarc TXT record. Lookup failures count as missing.
func CheckDMARC(ctx context.Context, domainName string) bool {
	domainName = strings.TrimSpace(strings.ToLower(domainName))
	if domainName == "" {
		return false
	}
	lookupCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	records, err := lookupTXT(lookupCtx, "_dmarc."+domainName)
	if err != nil {
		return false
	}
	return validDMARC(records)
}

func validDMARC(records []string) bool {
	for _, record := range records {
		tags := map[string]string{}
		for _, part := range strings.Split(record, ";") {
			part = strings.TrimSpace(part)
			if part == "" {
				continue
			}
			key, value, ok := strings.Cut(part, "=")
			if !ok {
				continue
			}
			tags[strings.ToLower(strings.TrimSpace(key))] = strings.TrimSpace(value)
		}
		if !strings.EqualFold(tags["v"], "DMARC1") {
			continue
		}
		switch strings.ToLower(tags["p"]) {
		case "none", "quarantine", "reject":
			return true
		}
	}
	return false
}
