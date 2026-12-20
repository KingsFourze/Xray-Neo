package fakedns

import (
	"context"
	"math"
	"math/big"
	"sync"

	"github.com/xtls/xray-core/app/dns/types"
	"github.com/xtls/xray-core/common/cache"
	"github.com/xtls/xray-core/common/errors"
	"github.com/xtls/xray-core/common/net"
)

var bigOne = big.NewInt(1)

type Holder struct {
	domainToIP cache.Lru
	ipRange    *net.IPNet
	nextIP     *big.Int // next candidate in ipRange; advances after each assign
	mu         sync.Mutex

	config *FakeDnsPool
}

func (fkdns *Holder) IsIPInIPPool(ip net.Address) bool {
	if ip.Family().IsDomain() {
		return false
	}
	return fkdns.ipRange.Contains(ip.IP())
}

func (fkdns *Holder) GetFakeIPForDomain3(domain string, ipv4, ipv6 bool) []net.Address {
	isIPv6 := fkdns.ipRange.IP.To4() == nil
	if (isIPv6 && ipv6) || (!isIPv6 && ipv4) {
		return fkdns.GetFakeIPForDomain(domain)
	}
	return []net.Address{}
}

func (fkdns *Holder) Start() error {
	if fkdns.config != nil && fkdns.config.IpPool != "" && fkdns.config.LruSize != 0 {
		return fkdns.initializeFromConfig()
	}
	return errors.New("invalid fakeDNS setting")
}

func (fkdns *Holder) Close() error {
	// nothing to do for now, just wait GC
	return nil
}

func NewFakeDNSHolder() (*Holder, error) {
	var fkdns *Holder
	var err error

	if fkdns, err = NewFakeDNSHolderConfigOnly(nil); err != nil {
		return nil, errors.New("Unable to create Fake Dns Engine").Base(err)
	}
	err = fkdns.initialize(dns.FakeIPv4Pool, 65535)
	if err != nil {
		return nil, err
	}
	return fkdns, nil
}

func NewFakeDNSHolderConfigOnly(conf *FakeDnsPool) (*Holder, error) {
	return &Holder{config: conf}, nil
}

func (fkdns *Holder) initializeFromConfig() error {
	return fkdns.initialize(fkdns.config.IpPool, int(fkdns.config.LruSize))
}

func (fkdns *Holder) initialize(ipPoolCidr string, lruSize int) error {
	var ipRange *net.IPNet
	var err error

	if _, ipRange, err = net.ParseCIDR(ipPoolCidr); err != nil {
		return errors.New("Unable to parse CIDR for Fake DNS IP assignment").Base(err)
	}

	ones, bits := ipRange.Mask.Size()
	rooms := bits - ones
	if math.Log2(float64(lruSize)) >= float64(rooms) {
		return errors.New("LRU size is bigger than subnet size")
	}
	fkdns.domainToIP = cache.NewLru(lruSize)
	fkdns.ipRange = ipRange
	// Fixed-width form so big.Int.Bytes() never strips a leading zero and
	// net.IPAddress rejects the slice (len must be 4 or 16).
	fkdns.nextIP = big.NewInt(0).SetBytes(ipToFixedBytes(ipRange.IP))
	return nil
}

// ipToFixedBytes returns a 4- or 16-byte big-endian IP for big.Int conversion.
func ipToFixedBytes(ip net.IP) []byte {
	if v4 := ip.To4(); v4 != nil {
		out := make([]byte, net.IPv4len)
		copy(out, v4)
		return out
	}
	out := make([]byte, net.IPv6len)
	copy(out, ip.To16())
	return out
}

// nextIPAddress builds a net.Address from nextIP, always padding to the pool width.
// big.Int.Bytes() omits leading zeros; without padding, addresses like 10.0.0.1 become
// a 3-byte slice, IPAddress returns nil, and reverse lookup / assignment can hang.
func (fkdns *Holder) nextIPAddress() net.Address {
	width := net.IPv4len
	if fkdns.ipRange.IP.To4() == nil {
		width = net.IPv6len
	}
	raw := fkdns.nextIP.Bytes()
	if len(raw) > width {
		raw = raw[len(raw)-width:]
	}
	padded := make([]byte, width)
	copy(padded[width-len(raw):], raw)
	return net.IPAddress(padded)
}

func (fkdns *Holder) nextIPInPool() bool {
	return fkdns.ipRange.Contains(fkdns.nextIPAddress().IP())
}

func (fkdns *Holder) resetNextIP() {
	fkdns.nextIP.SetBytes(ipToFixedBytes(fkdns.ipRange.IP))
}

// GetFakeIPForDomain checks and generates a fake IP for a domain name
func (fkdns *Holder) GetFakeIPForDomain(domain string) []net.Address {
	fkdns.mu.Lock()
	defer fkdns.mu.Unlock()
	if v, ok := fkdns.domainToIP.Get(domain); ok {
		return []net.Address{v.(net.Address)}
	}

	// Sequential assign within the pool (FakeDNS IPs are internal-only).
	var ip net.Address
	for {
		ip = fkdns.nextIPAddress()

		// if we run for a long time, we may go back to beginning and start seeing the IP in use
		if _, ok := fkdns.domainToIP.PeekKeyFromValue(ip); !ok {
			break
		}

		fkdns.nextIP.Add(fkdns.nextIP, bigOne)
		if !fkdns.nextIPInPool() {
			fkdns.resetNextIP()
		}
	}
	fkdns.domainToIP.Put(domain, ip)
	fkdns.nextIP.Add(fkdns.nextIP, bigOne)
	if !fkdns.nextIPInPool() {
		fkdns.resetNextIP()
	}
	return []net.Address{ip}
}

// GetDomainFromFakeDNS checks if an IP is a fake IP and have corresponding domain name
func (fkdns *Holder) GetDomainFromFakeDNS(ip net.Address) string {
	if !ip.Family().IsIP() || !fkdns.ipRange.Contains(ip.IP()) {
		return ""
	}
	if k, ok := fkdns.domainToIP.GetKeyFromValue(ip); ok {
		return k.(string)
	}
	if errors.InfoEnabled() {
		errors.LogInfo(context.Background(), "A fake ip request to ", ip, ", however there is no matching domain name in fake DNS")
	}
	return ""
}

type HolderMulti struct {
	holders []*Holder

	config *FakeDnsPoolMulti
}

func (h *HolderMulti) IsIPInIPPool(ip net.Address) bool {
	if ip.Family().IsDomain() {
		return false
	}
	for _, v := range h.holders {
		if v.IsIPInIPPool(ip) {
			return true
		}
	}
	return false
}

func (h *HolderMulti) GetFakeIPForDomain3(domain string, ipv4, ipv6 bool) []net.Address {
	var ret []net.Address
	for _, v := range h.holders {
		ret = append(ret, v.GetFakeIPForDomain3(domain, ipv4, ipv6)...)
	}
	return ret
}

func (h *HolderMulti) GetFakeIPForDomain(domain string) []net.Address {
	var ret []net.Address
	for _, v := range h.holders {
		ret = append(ret, v.GetFakeIPForDomain(domain)...)
	}
	return ret
}

func (h *HolderMulti) GetDomainFromFakeDNS(ip net.Address) string {
	for _, v := range h.holders {
		if domain := v.GetDomainFromFakeDNS(ip); domain != "" {
			return domain
		}
	}
	return ""
}

func (h *HolderMulti) Start() error {
	for _, v := range h.holders {
		if v.config != nil && v.config.IpPool != "" && v.config.LruSize != 0 {
			if err := v.Start(); err != nil {
				return errors.New("Cannot start all fake dns pools").Base(err)
			}
		} else {
			return errors.New("invalid fakeDNS setting")
		}
	}
	return nil
}

func (h *HolderMulti) Close() error {
	var errs []error
	for _, v := range h.holders {
		errs = append(errs, v.Close())
	}
	return errors.Combine(errs...)
}

func (h *HolderMulti) createHolderGroups() error {
	for _, v := range h.config.Pools {
		holder, err := NewFakeDNSHolderConfigOnly(v)
		if err != nil {
			return err
		}
		h.holders = append(h.holders, holder)
	}
	return nil
}

func NewFakeDNSHolderMulti(conf *FakeDnsPoolMulti) (*HolderMulti, error) {
	holderMulti := &HolderMulti{config: conf}
	if err := holderMulti.createHolderGroups(); err != nil {
		return nil, err
	}
	return holderMulti, nil
}
