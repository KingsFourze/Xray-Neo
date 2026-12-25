package dns

import (
	"context"
	go_errors "errors"
	"time"

	"github.com/xtls/xray-core/app/dns/types"
	"github.com/xtls/xray-core/common/errors"
	"github.com/xtls/xray-core/common/log"
	"github.com/xtls/xray-core/common/net"
	"github.com/xtls/xray-core/common/signal/pubsub"
)

type CachedNameserver interface {
	getCacheController() *CacheController

	sendQuery(ctx context.Context, noResponseErrCh chan<- error, fqdn string, option dns.IPOption)
}

func lookupCache(ctx context.Context, s CachedNameserver, fqdn string, option dns.IPOption) ([]net.IP, uint32, error, bool) {
	cache := s.getCacheController()
	if cache.disableCache {
		if errors.DebugEnabled() {
			errors.LogDebug(ctx, "DNS cache is disabled. Querying IP for ", fqdn, " at ", cache.name)
		}
		return nil, 0, nil, false
	}
	if rec := cache.findRecords(fqdn); rec != nil {
		ips, ttl, err := merge(option, rec.A, rec.AAAA)
		if !go_errors.Is(err, errRecordNotFound) {
			if ttl > 0 {
				if errors.DebugEnabled() {
					errors.LogDebugInner(ctx, err, cache.name, " cache HIT ", fqdn, " -> ", ips)
				}
				if log.DNSEnabled() {
					log.Record(&log.DNSLog{Server: cache.name, Domain: fqdn, Result: ips, Status: log.DNSCacheHit, Elapsed: 0, Error: err})
				}
				return ips, uint32(ttl), err, true
			}
			if cache.serveStale && (cache.serveExpiredTTL == 0 || cache.serveExpiredTTL < ttl) {
				if errors.DebugEnabled() {
					errors.LogDebugInner(ctx, err, cache.name, " cache OPTIMISTE ", fqdn, " -> ", ips)
				}
				if log.DNSEnabled() {
					log.Record(&log.DNSLog{Server: cache.name, Domain: fqdn, Result: ips, Status: log.DNSCacheOptimiste, Elapsed: 0, Error: err})
				}
				go pull(ctx, s, fqdn, option)
				return ips, 1, err, true
			}
		}
	}
	return nil, 0, nil, false
}

// queryIP is called from dns.Server->queryIPTimeout
func queryIP(ctx context.Context, s CachedNameserver, domain string, option dns.IPOption) ([]net.IP, uint32, error) {
	fqdn := Fqdn(domain)
	if ips, ttl, err, hit := lookupCache(ctx, s, fqdn, option); hit {
		return ips, ttl, err
	}
	if timeout := clientTimeout(ctx); timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}
	return fetch(ctx, s, fqdn, option)
}

func pull(ctx context.Context, s CachedNameserver, fqdn string, option dns.IPOption) {
	// Refresh independently of the expired query, within the DNS server lifetime.
	root := context.WithoutCancel(ctx)
	if _, ok := ctx.Value(dnsKey{}).(*DNS); ok {
		root = toDnsContext(ctx, s.getCacheController().name)
	}
	nctx, cancel := context.WithTimeout(root, 8*time.Second)
	defer cancel()

	fetch(nctx, s, fqdn, option)
}

func fetch(ctx context.Context, s CachedNameserver, fqdn string, option dns.IPOption) ([]net.IP, uint32, error) {
	key := fqdn
	switch {
	case option.IPv4Enable && option.IPv6Enable:
		key = key + "46"
	case option.IPv4Enable:
		key = key + "4"
	case option.IPv6Enable:
		key = key + "6"
	}

	// Shared singleflight lookup runs within the DNS server lifecycle and its own timeout
	// so canceling one caller does not abort the query for other concurrent waiters.
	ch := s.getCacheController().requestGroup.DoChan(key, func() (any, error) {
		sharedCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 8*time.Second)
		defer cancel()
		if server, ok := ctx.Value(dnsKey{}).(*DNS); ok {
			defer context.AfterFunc(server.ctx, cancel)()
		}
		return doFetch(sharedCtx, s, fqdn, option), nil
	})
	select {
	case <-ctx.Done():
		return nil, 0, ctx.Err()
	case res := <-ch:
		ret := res.Val.(result)
		return ret.ips, ret.ttl, ret.error
	}
}

type result struct {
	ips []net.IP
	ttl uint32
	error
}

func doFetch(ctx context.Context, s CachedNameserver, fqdn string, option dns.IPOption) result {
	sub4, sub6 := s.getCacheController().registerSubscribers(fqdn, option)
	defer closeSubscribers(sub4, sub6)

	noResponseErrCh := make(chan error, 2)
	onEvent := func(sub *pubsub.Subscriber) (*IPRecord, error) {
		if sub == nil {
			return nil, nil
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case err := <-noResponseErrCh:
			return nil, err
		case msg := <-sub.Wait():
			sub.Close()
			return msg.(*IPRecord), nil // should panic
		}
	}

	start := time.Now()
	s.sendQuery(ctx, noResponseErrCh, fqdn, option)

	rec4, err4 := onEvent(sub4)
	rec6, err6 := onEvent(sub6)

	var errs []error
	if err4 != nil {
		errs = append(errs, err4)
	}
	if err6 != nil {
		errs = append(errs, err6)
	}

	ips, ttl, err := merge(option, rec4, rec6, errs...)
	var rTTL uint32
	if ttl > 0 {
		rTTL = uint32(ttl)
	} else if ttl == 0 && go_errors.Is(err, errRecordNotFound) {
		rTTL = 0
	} else { // edge case: where a fast rep's ttl expires during the rtt of a slower, parallel query
		rTTL = 1
	}

	if log.DNSEnabled() {
		log.Record(&log.DNSLog{Server: s.getCacheController().name, Domain: fqdn, Result: ips, Status: log.DNSQueried, Elapsed: time.Since(start), Error: err})
	}
	return result{ips, rTTL, err}
}

func merge(option dns.IPOption, rec4 *IPRecord, rec6 *IPRecord, errs ...error) ([]net.IP, int32, error) {
	var rTTL int32 = dns.DefaultTTL

	mergeReq := option.IPv4Enable && option.IPv6Enable

	var ips4, ips6 []net.IP
	var ttl4, ttl6 int32
	var err4, err6 error
	if option.IPv4Enable {
		ips4, ttl4, err4 = rec4.getIPs() // it's safe
	}
	if option.IPv6Enable {
		ips6, ttl6, err6 = rec6.getIPs()
	}

	if option.IPv4Enable && (!mergeReq || go_errors.Is(err4, errRecordNotFound)) {
		return ips4, ttl4, err4
	}
	if option.IPv6Enable && (!mergeReq || go_errors.Is(err6, errRecordNotFound)) {
		return ips6, ttl6, err6
	}

	var allIPs []net.IP
	if mergeReq {
		allIPs = make([]net.IP, 0, len(ips4)+len(ips6))
	}
	if option.IPv4Enable {
		if ttl4 < rTTL {
			rTTL = ttl4
		}
		if len(ips4) > 0 {
			allIPs = append(allIPs, ips4...)
		} else {
			errs = append(errs, err4)
		}
	}
	if option.IPv6Enable {
		if ttl6 < rTTL {
			rTTL = ttl6
		}
		if len(ips6) > 0 {
			allIPs = append(allIPs, ips6...)
		} else {
			errs = append(errs, err6)
		}
	}

	if len(allIPs) > 0 {
		return allIPs, rTTL, nil
	}
	return nil, rTTL, mergeQueryErrors(errs)
}
