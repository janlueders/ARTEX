package server

import (
	"context"
	"database/sql"
	"errors"
	"net"
	"strings"

	"github.com/Autumn-27/artex/db"
)

// settingGlobalEgressAllow is the operator-editable global egress allowlist:
// domains (and CIDRs/IPs) every task's sandbox may always reach, regardless of
// its own target scope. It exists for dev/doc/tooling sources — GitHub, package
// registries, documentation sites, a DoH resolver, certificate-transparency —
// which agents routinely need but which are not attack targets, so re-approving
// them per task (as operator scope) is pure friction. One entry per line; an
// explicitly stored empty value means "no global allowlist", while an unset
// value falls back to defaultGlobalEgressAllow.
const settingGlobalEgressAllow = "global_egress_allow"

// defaultGlobalEgressAllow is the built-in allowlist applied when the operator
// has not stored one. A root domain covers its subdomains (the egress policy
// matches host == domain || host endsWith "."+domain), so e.g. github.com also
// covers api.github.com and githubusercontent.com covers raw./objects./gist..
var defaultGlobalEgressAllow = []string{
	// Source hosting
	"github.com", "githubusercontent.com", "gitlab.com", "bitbucket.org",
	// Package registries
	"pypi.org", "pythonhosted.org", "npmjs.org", "npmjs.com", "golang.org", "go.dev", "crates.io", "rubygems.org",
	// Recon / DNS discovery
	"crt.sh", "dns.google", "cloudflare-dns.com",
	// Documentation / reference
	"developer.mozilla.org", "stackoverflow.com", "readthedocs.io", "kernel.org",
}

// globalEgressAllowList returns the effective global egress allowlist: the stored
// operator value when one is set (one entry per line; an empty stored value means
// "none"), otherwise the built-in defaults. Returned entries are normalized.
func globalEgressAllowList(pg *db.DB) []string {
	return globalEgressAllowListContext(context.Background(), pg)
}

// globalEgressAllowListContext is globalEgressAllowList honoring ctx. A failed
// read grants nothing, so a stored "none" is never replaced by the defaults.
func globalEgressAllowListContext(ctx context.Context, pg *db.DB) []string {
	if pg == nil {
		return nil
	}
	var v string
	err := pg.QueryRowContext(ctx, `SELECT value FROM settings WHERE key=$1`, settingGlobalEgressAllow).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return append([]string(nil), defaultGlobalEgressAllow...)
	}
	if err != nil {
		return nil
	}
	return parseEgressAllowList(v)
}

// taskOwnEgress drops the entries that only the global allowlist contributed, so
// a caller can tell whether the task's own scope grants any egress.
func taskOwnEgress(pg *db.DB, scopeDomains, scopeCIDRs []string) (domains, cidrs []string) {
	globalDomains, globalCIDRs := splitEgressAllow(globalEgressAllowList(pg))
	global := map[string]bool{}
	for _, d := range globalDomains {
		global[db.FormatScopeDomainWire(d, false, 0)] = true
	}
	for _, c := range globalCIDRs {
		global[db.FormatScopeCIDRWire(c, 0)] = true
	}
	for _, d := range scopeDomains {
		if !global[d] {
			domains = append(domains, d)
		}
	}
	for _, c := range scopeCIDRs {
		if !global[c] {
			cidrs = append(cidrs, c)
		}
	}
	return domains, cidrs
}

// parseEgressAllowList splits a stored allowlist (newline / comma / whitespace
// separated) into trimmed, lowercased, de-duplicated entries. A leading "*." or
// "." wildcard prefix is stripped so an entry reads as a bare domain, matching
// how the sandbox scope treats domains.
func parseEgressAllowList(v string) []string {
	fields := strings.FieldsFunc(v, func(r rune) bool {
		return r == '\n' || r == '\r' || r == ',' || r == ' ' || r == '\t' || r == ';'
	})
	seen := map[string]bool{}
	out := make([]string, 0, len(fields))
	for _, f := range fields {
		e := strings.ToLower(strings.TrimSpace(f))
		e = strings.TrimPrefix(e, "*.")
		e = strings.TrimPrefix(e, ".")
		if e == "" || seen[e] {
			continue
		}
		seen[e] = true
		out = append(out, e)
	}
	return out
}

// splitEgressAllow classifies allowlist entries into domains and CIDRs/IPs. An
// entry with a mask ("10.0.0.0/8") or a bare IP ("10.0.0.1") is a CIDR/address;
// everything else is a domain. NewEgressPolicy reads a bare address as a host
// prefix, so a bare IP is handed through unchanged.
func splitEgressAllow(entries []string) (domains, cidrs []string) {
	for _, e := range entries {
		if strings.Contains(e, "/") || net.ParseIP(e) != nil {
			cidrs = append(cidrs, e)
		} else {
			domains = append(domains, e)
		}
	}
	return domains, cidrs
}
