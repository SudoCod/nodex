// Package store persists networks, devices and change events in SQLite.
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/netip"
	"sort"
	"strings"
	"time"

	_ "modernc.org/sqlite"

	"github.com/SudoCod/nodex/internal/asn"
)

// Network is a network Nodex has been connected to.
type Network struct {
	ID          int64     `json:"id"`
	Fingerprint string    `json:"fingerprint"`
	Name        string    `json:"name"`
	SSID        string    `json:"ssid"`
	Subnet      string    `json:"subnet"`
	GatewayIP   string    `json:"gateway_ip"`
	GatewayMAC  string    `json:"gateway_mac"`
	DNS         []string  `json:"dns"`
	FirstSeen   time.Time `json:"first_seen"`
	LastSeen    time.Time `json:"last_seen"`
	ScanCount   int64     `json:"scan_count"`
	DeviceCount int64     `json:"device_count"`
	// Mode is the user's decision for this network (see package policy);
	// "" means not decided yet.
	Mode      string    `json:"mode"`
	ModeSetAt time.Time `json:"mode_set_at"`
	// Authorized records that the user confirmed they own the network or
	// have the owner's permission to scan it.
	Authorized bool `json:"authorized"`
	// PublicIP is the address the network's router uses on the internet
	// side, as the router reported it over UPnP; NAT describes what that
	// address says about the connection (see package upstream).
	PublicIP   string    `json:"public_ip,omitempty"`
	NAT        string    `json:"nat,omitempty"`
	PublicIPAt time.Time `json:"public_ip_at"`
	// UpstreamMode is the user's decision for beyond the gateway (see
	// package policy): "passive" unless they turned on route tracing.
	UpstreamMode      string    `json:"upstream_mode"`
	UpstreamModeSetAt time.Time `json:"upstream_mode_set_at"`
}

// Device is a host seen on a network.
type Device struct {
	ID            int64     `json:"id"`
	NetworkID     int64     `json:"network_id"`
	MAC           string    `json:"mac"`
	IP            string    `json:"ip"`
	Hostname      string    `json:"hostname"`
	Vendor        string    `json:"vendor"`
	Name          string    `json:"name"`         // friendly name the device announced
	Model         string    `json:"model"`        // announced model
	Manufacturer  string    `json:"manufacturer"` // announced manufacturer
	Services      []string  `json:"services"`     // announced services, e.g. "_ipp._tcp", "upnp:MediaRenderer"
	RandomizedMAC bool      `json:"randomized_mac"`
	IsSelf        bool      `json:"is_self"`
	IsGateway     bool      `json:"is_gateway"`
	FirstSeen     time.Time `json:"first_seen"`
	LastSeen      time.Time `json:"last_seen"`
	SeenCount     int64     `json:"seen_count"`
}

// Event records a change Nodex noticed.
type Event struct {
	ID        int64     `json:"id"`
	NetworkID int64     `json:"network_id"`
	DeviceID  *int64    `json:"device_id,omitempty"`
	Kind      string    `json:"kind"`
	Detail    string    `json:"detail"`
	At        time.Time `json:"at"`
}

// Event kinds.
const (
	EventNetworkDiscovered = "network_discovered"
	EventNetworkJoined     = "network_joined"
	EventDeviceNew         = "device_new"
	EventDeviceIPChanged   = "device_ip_changed"
	EventPublicIPChanged   = "public_ip_changed"
)

// Store is the Nodex database.
type Store struct {
	db *sql.DB
}

// Open opens (and migrates) the database at path.
func Open(path string) (*Store, error) {
	dsn := path + "?_pragma=foreign_keys(1)&_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1) // SQLite allows one writer; serialise access.
	s := &Store{db: db}
	if err := s.migrate(); err != nil {
		db.Close()
		return nil, fmt.Errorf("migrate: %w", err)
	}
	return s, nil
}

// Close closes the database.
func (s *Store) Close() error { return s.db.Close() }

// migrations are applied in order; PRAGMA user_version records progress.
var migrations = []string{
	`CREATE TABLE networks (
		id          INTEGER PRIMARY KEY,
		fingerprint TEXT    NOT NULL UNIQUE,
		name        TEXT    NOT NULL DEFAULT '',
		ssid        TEXT    NOT NULL DEFAULT '',
		subnet      TEXT    NOT NULL,
		gateway_ip  TEXT    NOT NULL,
		gateway_mac TEXT    NOT NULL DEFAULT '',
		dns         TEXT    NOT NULL DEFAULT '',
		first_seen  INTEGER NOT NULL,
		last_seen   INTEGER NOT NULL,
		scan_count  INTEGER NOT NULL DEFAULT 0
	);
	CREATE TABLE devices (
		id             INTEGER PRIMARY KEY,
		network_id     INTEGER NOT NULL REFERENCES networks(id) ON DELETE CASCADE,
		mac            TEXT    NOT NULL,
		ip             TEXT    NOT NULL,
		hostname       TEXT    NOT NULL DEFAULT '',
		vendor         TEXT    NOT NULL DEFAULT '',
		randomized_mac INTEGER NOT NULL DEFAULT 0,
		is_self        INTEGER NOT NULL DEFAULT 0,
		is_gateway     INTEGER NOT NULL DEFAULT 0,
		first_seen     INTEGER NOT NULL,
		last_seen      INTEGER NOT NULL,
		seen_count     INTEGER NOT NULL DEFAULT 0,
		UNIQUE (network_id, mac)
	);
	CREATE TABLE events (
		id         INTEGER PRIMARY KEY,
		network_id INTEGER NOT NULL REFERENCES networks(id) ON DELETE CASCADE,
		device_id  INTEGER REFERENCES devices(id) ON DELETE CASCADE,
		kind       TEXT    NOT NULL,
		detail     TEXT    NOT NULL DEFAULT '',
		at         INTEGER NOT NULL
	);
	CREATE INDEX events_network_at ON events (network_id, at DESC);`,

	// 2: consent. Networks start undecided (mode ''); settings hold the
	// user's acceptance of the agreement.
	`ALTER TABLE networks ADD COLUMN mode TEXT NOT NULL DEFAULT '';
	ALTER TABLE networks ADD COLUMN mode_set_at INTEGER NOT NULL DEFAULT 0;
	ALTER TABLE networks ADD COLUMN authorized INTEGER NOT NULL DEFAULT 0;
	CREATE TABLE settings (
		key        TEXT PRIMARY KEY,
		value      TEXT NOT NULL,
		updated_at INTEGER NOT NULL
	);`,

	// 3: what devices announce about themselves (mDNS, UPnP).
	`ALTER TABLE devices ADD COLUMN name TEXT NOT NULL DEFAULT '';
	ALTER TABLE devices ADD COLUMN model TEXT NOT NULL DEFAULT '';
	ALTER TABLE devices ADD COLUMN manufacturer TEXT NOT NULL DEFAULT '';
	ALTER TABLE devices ADD COLUMN services TEXT NOT NULL DEFAULT '';`,

	// 4: upstream of the gateway: the router's public address.
	`ALTER TABLE networks ADD COLUMN public_ip TEXT NOT NULL DEFAULT '';
	ALTER TABLE networks ADD COLUMN nat TEXT NOT NULL DEFAULT '';
	ALTER TABLE networks ADD COLUMN public_ip_at INTEGER NOT NULL DEFAULT 0;`,

	// 5: remote hosts this computer talked to while on a network (opt-in).
	`CREATE TABLE remote_hosts (
		id         INTEGER PRIMARY KEY,
		network_id INTEGER NOT NULL REFERENCES networks(id) ON DELETE CASCADE,
		ip         TEXT    NOT NULL,
		hostname   TEXT    NOT NULL DEFAULT '',
		services   TEXT    NOT NULL DEFAULT '',
		first_seen INTEGER NOT NULL,
		last_seen  INTEGER NOT NULL,
		seen_count INTEGER NOT NULL DEFAULT 0,
		UNIQUE (network_id, ip)
	);
	CREATE INDEX remote_hosts_network_seen ON remote_hosts (network_id, last_seen DESC);`,

	// 6: the route from the network to the internet (traceroute).
	`CREATE TABLE path_hops (
		network_id INTEGER NOT NULL REFERENCES networks(id) ON DELETE CASCADE,
		hop        INTEGER NOT NULL,
		ip         TEXT    NOT NULL DEFAULT '',
		rtt_ms     REAL    NOT NULL DEFAULT 0,
		PRIMARY KEY (network_id, hop)
	);
	ALTER TABLE networks ADD COLUMN path_target TEXT NOT NULL DEFAULT '';
	ALTER TABLE networks ADD COLUMN path_reached INTEGER NOT NULL DEFAULT 0;
	ALTER TABLE networks ADD COLUMN path_at INTEGER NOT NULL DEFAULT 0;`,

	// 7: routes to the hosts this computer talks to, learned in the
	// background, and the names of the routers on them.
	`CREATE TABLE routes (
		network_id INTEGER NOT NULL REFERENCES networks(id) ON DELETE CASCADE,
		dest       TEXT    NOT NULL,
		reached    INTEGER NOT NULL DEFAULT 0,
		traced_at  INTEGER NOT NULL,
		PRIMARY KEY (network_id, dest)
	);
	CREATE TABLE route_hops (
		network_id INTEGER NOT NULL,
		dest       TEXT    NOT NULL,
		hop        INTEGER NOT NULL,
		ip         TEXT    NOT NULL DEFAULT '',
		rtt_ms     REAL    NOT NULL DEFAULT 0,
		PRIMARY KEY (network_id, dest, hop),
		FOREIGN KEY (network_id, dest) REFERENCES routes(network_id, dest) ON DELETE CASCADE
	);
	CREATE TABLE router_names (
		network_id INTEGER NOT NULL REFERENCES networks(id) ON DELETE CASCADE,
		ip         TEXT    NOT NULL,
		hostname   TEXT    NOT NULL DEFAULT '',
		looked_at  INTEGER NOT NULL,
		PRIMARY KEY (network_id, ip)
	);`,

	// 8: a separate mode beyond the gateway; every network starts passive.
	`ALTER TABLE networks ADD COLUMN upstream_mode TEXT NOT NULL DEFAULT 'passive';
	ALTER TABLE networks ADD COLUMN upstream_mode_set_at INTEGER NOT NULL DEFAULT 0;`,
}

func (s *Store) migrate() error {
	var version int
	if err := s.db.QueryRow(`PRAGMA user_version`).Scan(&version); err != nil {
		return err
	}
	for i := version; i < len(migrations); i++ {
		tx, err := s.db.Begin()
		if err != nil {
			return err
		}
		if _, err := tx.Exec(migrations[i]); err != nil {
			tx.Rollback()
			return fmt.Errorf("migration %d: %w", i+1, err)
		}
		if _, err := tx.Exec(fmt.Sprintf(`PRAGMA user_version = %d`, i+1)); err != nil {
			tx.Rollback()
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
	}
	return nil
}

func ms(t time.Time) int64     { return t.UnixMilli() }
func fromMS(v int64) time.Time { return time.UnixMilli(v) }
func splitList(s string) []string {
	if s == "" {
		return []string{}
	}
	return strings.Split(s, ",")
}

// ErrNotFound is returned when a record does not exist.
var ErrNotFound = errors.New("not found")

// NetworkObservation is what a scan learned about the current network.
type NetworkObservation struct {
	Fingerprint string
	SSID        string
	Subnet      string
	GatewayIP   string
	GatewayMAC  string
	DNS         []string
}

// UpsertNetwork records a scan of a network and reports whether it is new.
func (s *Store) UpsertNetwork(ctx context.Context, o NetworkObservation, at time.Time) (Network, bool, error) {
	var id int64
	err := s.db.QueryRowContext(ctx, `SELECT id FROM networks WHERE fingerprint = ?`, o.Fingerprint).Scan(&id)
	isNew := errors.Is(err, sql.ErrNoRows)
	dns := strings.Join(o.DNS, ",")
	switch {
	case isNew:
		name := o.SSID
		if name == "" {
			name = o.Subnet
		}
		res, err := s.db.ExecContext(ctx, `
			INSERT INTO networks (fingerprint, name, ssid, subnet, gateway_ip, gateway_mac, dns, first_seen, last_seen, scan_count)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, 1)`,
			o.Fingerprint, name, o.SSID, o.Subnet, o.GatewayIP, o.GatewayMAC, dns, ms(at), ms(at))
		if err != nil {
			return Network{}, false, err
		}
		if id, err = res.LastInsertId(); err != nil {
			return Network{}, false, err
		}
	case err != nil:
		return Network{}, false, err
	default:
		_, err := s.db.ExecContext(ctx, `
			UPDATE networks SET
				name = CASE WHEN name = subnet AND ? <> '' THEN ? ELSE name END,
				ssid = ?, subnet = ?, gateway_ip = ?,
				gateway_mac = CASE WHEN ? <> '' THEN ? ELSE gateway_mac END,
				dns = ?, last_seen = ?, scan_count = scan_count + 1
			WHERE id = ?`,
			o.SSID, o.SSID, o.SSID, o.Subnet, o.GatewayIP, o.GatewayMAC, o.GatewayMAC, dns, ms(at), id)
		if err != nil {
			return Network{}, false, err
		}
	}
	n, err := s.GetNetwork(ctx, id)
	return n, isNew, err
}

const networkCols = `n.id, n.fingerprint, n.name, n.ssid, n.subnet, n.gateway_ip, n.gateway_mac, n.dns,
	n.first_seen, n.last_seen, n.scan_count,
	(SELECT COUNT(*) FROM devices d WHERE d.network_id = n.id), n.mode, n.mode_set_at, n.authorized,
	n.public_ip, n.nat, n.public_ip_at, n.upstream_mode, n.upstream_mode_set_at`

type scanner interface{ Scan(...any) error }

func scanNetwork(r scanner) (Network, error) {
	var n Network
	var dns string
	var first, last, modeAt, publicAt, upAt int64
	err := r.Scan(&n.ID, &n.Fingerprint, &n.Name, &n.SSID, &n.Subnet, &n.GatewayIP, &n.GatewayMAC, &dns,
		&first, &last, &n.ScanCount, &n.DeviceCount, &n.Mode, &modeAt, &n.Authorized,
		&n.PublicIP, &n.NAT, &publicAt, &n.UpstreamMode, &upAt)
	if upAt > 0 {
		n.UpstreamModeSetAt = fromMS(upAt)
	}
	if publicAt > 0 {
		n.PublicIPAt = fromMS(publicAt)
	}
	n.DNS, n.FirstSeen, n.LastSeen = splitList(dns), fromMS(first), fromMS(last)
	if modeAt > 0 {
		n.ModeSetAt = fromMS(modeAt)
	}
	return n, err
}

// GetNetwork returns one network.
func (s *Store) GetNetwork(ctx context.Context, id int64) (Network, error) {
	n, err := scanNetwork(s.db.QueryRowContext(ctx, `SELECT `+networkCols+` FROM networks n WHERE n.id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return n, ErrNotFound
	}
	return n, err
}

// ListNetworks returns all networks, most recently seen first.
func (s *Store) ListNetworks(ctx context.Context) ([]Network, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+networkCols+` FROM networks n ORDER BY n.last_seen DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	networks := []Network{}
	for rows.Next() {
		n, err := scanNetwork(rows)
		if err != nil {
			return nil, err
		}
		networks = append(networks, n)
	}
	return networks, rows.Err()
}

// RenameNetwork sets a user-friendly name for a network.
func (s *Store) RenameNetwork(ctx context.Context, id int64, name string) error {
	res, err := s.db.ExecContext(ctx, `UPDATE networks SET name = ? WHERE id = ?`, name, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// SetNetworkMode records the user's decision for a network.
func (s *Store) SetNetworkMode(ctx context.Context, id int64, mode string, authorized bool, at time.Time) error {
	res, err := s.db.ExecContext(ctx, `UPDATE networks SET mode = ?, authorized = ?, mode_set_at = ? WHERE id = ?`,
		mode, authorized, ms(at), id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// SetUpstreamMode records the user's decision for beyond a network's gateway.
func (s *Store) SetUpstreamMode(ctx context.Context, id int64, mode string, at time.Time) error {
	res, err := s.db.ExecContext(ctx, `UPDATE networks SET upstream_mode = ?, upstream_mode_set_at = ? WHERE id = ?`, mode, ms(at), id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// DeleteNetwork removes a network with all its devices and events.
func (s *Store) DeleteNetwork(ctx context.Context, id int64) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM networks WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// DeleteDevices removes all devices (and their events) and remote hosts of a network, keeping
// the network and the user's decision about it.
func (s *Store) DeleteDevices(ctx context.Context, networkID int64) error {
	if _, err := s.db.ExecContext(ctx, `DELETE FROM devices WHERE network_id = ?`, networkID); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx, `DELETE FROM remote_hosts WHERE network_id = ?`, networkID)
	return err
}

// SetPublicIP records the router's public address and returns the one
// recorded before ("" if none).
func (s *Store) SetPublicIP(ctx context.Context, networkID int64, ip, nat string, at time.Time) (string, error) {
	var old string
	err := s.db.QueryRowContext(ctx, `SELECT public_ip FROM networks WHERE id = ?`, networkID).Scan(&old)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	if err != nil {
		return "", err
	}
	_, err = s.db.ExecContext(ctx, `UPDATE networks SET public_ip = ?, nat = ?, public_ip_at = ? WHERE id = ?`,
		ip, nat, ms(at), networkID)
	return old, err
}

// ClearUpstream forgets what was learned beyond a network's gateway:
// the public address, the routes and the routers' names.
func (s *Store) ClearUpstream(ctx context.Context, networkID int64) error {
	if _, err := s.db.ExecContext(ctx, `DELETE FROM path_hops WHERE network_id = ?`, networkID); err != nil {
		return err
	}
	for _, q := range []string{`DELETE FROM route_hops WHERE network_id = ?`, `DELETE FROM routes WHERE network_id = ?`,
		`DELETE FROM router_names WHERE network_id = ?`} {
		if _, err := s.db.ExecContext(ctx, q, networkID); err != nil {
			return err
		}
	}
	_, err := s.db.ExecContext(ctx, `UPDATE networks SET public_ip = '', nat = '', public_ip_at = 0,
		path_target = '', path_reached = 0, path_at = 0 WHERE id = ?`, networkID)
	return err
}

// Route is a learned route from a network to one remote host.
type Route struct {
	Dest    string    `json:"dest"`
	Reached bool      `json:"reached"`
	At      time.Time `json:"at"`
	Hops    []PathHop `json:"hops"`
}

// SaveRoute replaces the route from a network to route.Dest.
func (s *Store) SaveRoute(ctx context.Context, networkID int64, r Route) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `DELETE FROM routes WHERE network_id = ? AND dest = ?`, networkID, r.Dest); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO routes (network_id, dest, reached, traced_at) VALUES (?, ?, ?, ?)`,
		networkID, r.Dest, r.Reached, ms(r.At)); err != nil {
		return err
	}
	for _, h := range r.Hops {
		if _, err := tx.ExecContext(ctx, `INSERT INTO route_hops (network_id, dest, hop, ip, rtt_ms) VALUES (?, ?, ?, ?, ?)`,
			networkID, r.Dest, h.Hop, h.IP, h.RTTms); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// RouteTimes returns when each destination's route was last traced.
func (s *Store) RouteTimes(ctx context.Context, networkID int64) (map[string]time.Time, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT dest, traced_at FROM routes WHERE network_id = ?`, networkID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]time.Time{}
	for rows.Next() {
		var dest string
		var at int64
		if err := rows.Scan(&dest, &at); err != nil {
			return nil, err
		}
		out[dest] = fromMS(at)
	}
	return out, rows.Err()
}

// ListRoutes returns every learned route of a network.
func (s *Store) ListRoutes(ctx context.Context, networkID int64) ([]Route, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT r.dest, r.reached, r.traced_at, h.hop, h.ip, h.rtt_ms
		FROM routes r LEFT JOIN route_hops h ON h.network_id = r.network_id AND h.dest = r.dest
		WHERE r.network_id = ? ORDER BY r.dest, h.hop`, networkID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Route{}
	for rows.Next() {
		var dest, ip sql.NullString
		var reached bool
		var at int64
		var hop sql.NullInt64
		var rtt sql.NullFloat64
		if err := rows.Scan(&dest, &reached, &at, &hop, &ip, &rtt); err != nil {
			return nil, err
		}
		if len(out) == 0 || out[len(out)-1].Dest != dest.String {
			out = append(out, Route{Dest: dest.String, Reached: reached, At: fromMS(at), Hops: []PathHop{}})
		}
		if hop.Valid {
			r := &out[len(out)-1]
			r.Hops = append(r.Hops, PathHop{Hop: int(hop.Int64), IP: ip.String, RTTms: rtt.Float64})
		}
	}
	return out, rows.Err()
}

// SetRouterName records a router's reverse-DNS name ("" if it has none).
func (s *Store) SetRouterName(ctx context.Context, networkID int64, ip, hostname string, at time.Time) error {
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO router_names (network_id, ip, hostname, looked_at) VALUES (?, ?, ?, ?)
		ON CONFLICT (network_id, ip) DO UPDATE SET hostname = excluded.hostname, looked_at = excluded.looked_at`,
		networkID, ip, hostname, ms(at))
	return err
}

// RouterNames returns the routers whose names were looked up, with when.
func (s *Store) RouterNames(ctx context.Context, networkID int64) (map[string]string, map[string]time.Time, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT ip, hostname, looked_at FROM router_names WHERE network_id = ?`, networkID)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	names, at := map[string]string{}, map[string]time.Time{}
	for rows.Next() {
		var ip, name string
		var t int64
		if err := rows.Scan(&ip, &name, &t); err != nil {
			return nil, nil, err
		}
		names[ip], at[ip] = name, fromMS(t)
	}
	return names, at, rows.Err()
}

// PathHop is one router on the route to the internet. IP is "" when the
// hop didn't answer.
type PathHop struct {
	Hop   int     `json:"hop"`
	IP    string  `json:"ip"`
	RTTms float64 `json:"rtt_ms"`
	// Owner is filled in by the API from the address-owner database; it
	// is not stored.
	Owner *asn.Owner `json:"owner,omitempty"`
}

// Path is the last traced route from a network to the internet.
type Path struct {
	Target  string    `json:"target"`
	Reached bool      `json:"reached"`
	At      time.Time `json:"at"`
	Hops    []PathHop `json:"hops"`
}

// SavePath replaces a network's route.
func (s *Store) SavePath(ctx context.Context, networkID int64, p Path) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, `UPDATE networks SET path_target = ?, path_reached = ?, path_at = ? WHERE id = ?`,
		p.Target, p.Reached, ms(p.At), networkID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM path_hops WHERE network_id = ?`, networkID); err != nil {
		return err
	}
	for _, h := range p.Hops {
		if _, err := tx.ExecContext(ctx, `INSERT INTO path_hops (network_id, hop, ip, rtt_ms) VALUES (?, ?, ?, ?)`,
			networkID, h.Hop, h.IP, h.RTTms); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// GetPath returns a network's last traced route (empty if never traced).
func (s *Store) GetPath(ctx context.Context, networkID int64) (Path, error) {
	var p Path
	var at int64
	err := s.db.QueryRowContext(ctx, `SELECT path_target, path_reached, path_at FROM networks WHERE id = ?`, networkID).
		Scan(&p.Target, &p.Reached, &at)
	if errors.Is(err, sql.ErrNoRows) {
		return p, ErrNotFound
	}
	if err != nil {
		return p, err
	}
	if at > 0 {
		p.At = fromMS(at)
	}
	rows, err := s.db.QueryContext(ctx, `SELECT hop, ip, rtt_ms FROM path_hops WHERE network_id = ? ORDER BY hop`, networkID)
	if err != nil {
		return p, err
	}
	defer rows.Close()
	p.Hops = []PathHop{}
	for rows.Next() {
		var h PathHop
		if err := rows.Scan(&h.Hop, &h.IP, &h.RTTms); err != nil {
			return p, err
		}
		p.Hops = append(p.Hops, h)
	}
	return p, rows.Err()
}

// RemoteHost is an internet host this computer talked to while on a
// network.
type RemoteHost struct {
	ID        int64     `json:"id"`
	NetworkID int64     `json:"network_id"`
	IP        string    `json:"ip"`
	Hostname  string    `json:"hostname"`
	Services  []string  `json:"services"` // e.g. "443", or "in:22" for connections to this computer
	FirstSeen time.Time `json:"first_seen"`
	LastSeen  time.Time `json:"last_seen"`
	SeenCount int64     `json:"seen_count"`
	// Owner is filled in by the API from the address-owner database; it
	// is not stored.
	Owner *asn.Owner `json:"owner,omitempty"`
}

// maxHostServices bounds how many ports are kept per remote host.
const maxHostServices = 16

// UpsertRemoteHost records that this computer was connected to ip. Services
// are added to those seen before; a hostname is only overwritten with a
// non-empty one.
func (s *Store) UpsertRemoteHost(ctx context.Context, networkID int64, ip, hostname string, services []string, at time.Time) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var prev string
	err = tx.QueryRowContext(ctx, `SELECT services FROM remote_hosts WHERE network_id = ? AND ip = ?`, networkID, ip).Scan(&prev)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	merged := splitList(prev)
	seen := map[string]bool{}
	for _, v := range merged {
		seen[v] = true
	}
	for _, v := range services {
		if !seen[v] && len(merged) < maxHostServices {
			seen[v] = true
			merged = append(merged, v)
		}
	}
	_, err = tx.ExecContext(ctx, `
		INSERT INTO remote_hosts (network_id, ip, hostname, services, first_seen, last_seen, seen_count)
		VALUES (?, ?, ?, ?, ?, ?, 1)
		ON CONFLICT (network_id, ip) DO UPDATE SET
			hostname = CASE WHEN excluded.hostname <> '' THEN excluded.hostname ELSE hostname END,
			services = excluded.services, last_seen = excluded.last_seen, seen_count = seen_count + 1`,
		networkID, ip, hostname, strings.Join(merged, ","), ms(at), ms(at))
	if err != nil {
		return err
	}
	return tx.Commit()
}

// ListRemoteHosts returns a network's remote hosts, most recently seen first.
func (s *Store) ListRemoteHosts(ctx context.Context, networkID int64, limit int) ([]RemoteHost, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, network_id, ip, hostname, services, first_seen, last_seen, seen_count
		FROM remote_hosts WHERE network_id = ? ORDER BY last_seen DESC, seen_count DESC LIMIT ?`, networkID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []RemoteHost{}
	for rows.Next() {
		var h RemoteHost
		var services string
		var first, last int64
		if err := rows.Scan(&h.ID, &h.NetworkID, &h.IP, &h.Hostname, &services, &first, &last, &h.SeenCount); err != nil {
			return nil, err
		}
		h.Services, h.FirstSeen, h.LastSeen = splitList(services), fromMS(first), fromMS(last)
		out = append(out, h)
	}
	return out, rows.Err()
}

// PruneRemoteHosts deletes hosts last seen before cutoff, and beyond the
// keep most recently seen per network.
func (s *Store) PruneRemoteHosts(ctx context.Context, cutoff time.Time, keep int) error {
	_, err := s.db.ExecContext(ctx, `
		DELETE FROM remote_hosts WHERE last_seen < ? OR id IN (
			SELECT id FROM (
				SELECT id, ROW_NUMBER() OVER (PARTITION BY network_id ORDER BY last_seen DESC) AS rank FROM remote_hosts
			) WHERE rank > ?)`, ms(cutoff), keep)
	return err
}

// DeleteAllRemoteHosts forgets every recorded remote host.
func (s *Store) DeleteAllRemoteHosts(ctx context.Context) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM remote_hosts`)
	return err
}

// Setting returns a stored setting and when it was last changed.
func (s *Store) Setting(ctx context.Context, key string) (string, time.Time, error) {
	var value string
	var at int64
	err := s.db.QueryRowContext(ctx, `SELECT value, updated_at FROM settings WHERE key = ?`, key).Scan(&value, &at)
	if errors.Is(err, sql.ErrNoRows) {
		return "", time.Time{}, ErrNotFound
	}
	return value, fromMS(at), err
}

// SetSetting stores a setting.
func (s *Store) SetSetting(ctx context.Context, key, value string, at time.Time) error {
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO settings (key, value, updated_at) VALUES (?, ?, ?)
		ON CONFLICT (key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at`,
		key, value, ms(at))
	return err
}

// DeleteSetting removes a setting.
func (s *Store) DeleteSetting(ctx context.Context, key string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM settings WHERE key = ?`, key)
	return err
}

// DeviceObservation is what a scan learned about one device.
type DeviceObservation struct {
	MAC           string
	IP            string
	Hostname      string
	Vendor        string
	Name          string
	Model         string
	Manufacturer  string
	Services      []string
	RandomizedMAC bool
	IsSelf        bool
	IsGateway     bool
}

// DeviceChange describes how an upsert changed a device.
type DeviceChange struct {
	New   bool
	OldIP string // set when the device's IP changed
}

// UpsertDevice records that a device was seen during a scan.
// Hostname and vendor are only overwritten with non-empty values,
// so information learned earlier is kept.
func (s *Store) UpsertDevice(ctx context.Context, networkID int64, o DeviceObservation, at time.Time) (Device, DeviceChange, error) {
	var change DeviceChange
	var id int64
	var oldIP string
	err := s.db.QueryRowContext(ctx, `SELECT id, ip FROM devices WHERE network_id = ? AND mac = ?`, networkID, o.MAC).
		Scan(&id, &oldIP)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		change.New = true
		res, err := s.db.ExecContext(ctx, `
			INSERT INTO devices (network_id, mac, ip, hostname, vendor, name, model, manufacturer, services,
				randomized_mac, is_self, is_gateway, first_seen, last_seen, seen_count)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 1)`,
			networkID, o.MAC, o.IP, o.Hostname, o.Vendor, o.Name, o.Model, o.Manufacturer, strings.Join(o.Services, ","),
			o.RandomizedMAC, o.IsSelf, o.IsGateway, ms(at), ms(at))
		if err != nil {
			return Device{}, change, err
		}
		if id, err = res.LastInsertId(); err != nil {
			return Device{}, change, err
		}
	case err != nil:
		return Device{}, change, err
	default:
		if oldIP != o.IP {
			change.OldIP = oldIP
		}
		services := strings.Join(o.Services, ",")
		_, err := s.db.ExecContext(ctx, `
			UPDATE devices SET ip = ?,
				hostname = CASE WHEN ? <> '' THEN ? ELSE hostname END,
				vendor   = CASE WHEN ? <> '' THEN ? ELSE vendor END,
				name     = CASE WHEN ? <> '' THEN ? ELSE name END,
				model    = CASE WHEN ? <> '' THEN ? ELSE model END,
				manufacturer = CASE WHEN ? <> '' THEN ? ELSE manufacturer END,
				services = CASE WHEN ? <> '' THEN ? ELSE services END,
				randomized_mac = ?, is_self = ?, is_gateway = ?,
				last_seen = ?, seen_count = seen_count + 1
			WHERE id = ?`,
			o.IP, o.Hostname, o.Hostname, o.Vendor, o.Vendor, o.Name, o.Name, o.Model, o.Model,
			o.Manufacturer, o.Manufacturer, services, services,
			o.RandomizedMAC, o.IsSelf, o.IsGateway, ms(at), id)
		if err != nil {
			return Device{}, change, err
		}
	}
	d, err := scanDevice(s.db.QueryRowContext(ctx, `SELECT `+deviceCols+` FROM devices WHERE id = ?`, id))
	return d, change, err
}

const deviceCols = `id, network_id, mac, ip, hostname, vendor, name, model, manufacturer, services,
	randomized_mac, is_self, is_gateway, first_seen, last_seen, seen_count`

func scanDevice(r scanner) (Device, error) {
	var d Device
	var first, last int64
	var services string
	err := r.Scan(&d.ID, &d.NetworkID, &d.MAC, &d.IP, &d.Hostname, &d.Vendor, &d.Name, &d.Model, &d.Manufacturer,
		&services, &d.RandomizedMAC, &d.IsSelf, &d.IsGateway, &first, &last, &d.SeenCount)
	d.FirstSeen, d.LastSeen, d.Services = fromMS(first), fromMS(last), splitList(services)
	return d, err
}

// ListDevices returns the devices of a network, sorted by IP address.
func (s *Store) ListDevices(ctx context.Context, networkID int64) ([]Device, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+deviceCols+` FROM devices WHERE network_id = ?`, networkID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	devices := []Device{}
	for rows.Next() {
		d, err := scanDevice(rows)
		if err != nil {
			return nil, err
		}
		devices = append(devices, d)
	}
	sort.Slice(devices, func(i, j int) bool {
		a, errA := netip.ParseAddr(devices[i].IP)
		b, errB := netip.ParseAddr(devices[j].IP)
		if errA != nil || errB != nil {
			return devices[i].IP < devices[j].IP
		}
		return a.Less(b)
	})
	return devices, rows.Err()
}

// AddEvent records an event.
func (s *Store) AddEvent(ctx context.Context, e Event) (Event, error) {
	res, err := s.db.ExecContext(ctx, `INSERT INTO events (network_id, device_id, kind, detail, at) VALUES (?, ?, ?, ?, ?)`,
		e.NetworkID, e.DeviceID, e.Kind, e.Detail, ms(e.At))
	if err != nil {
		return e, err
	}
	e.ID, err = res.LastInsertId()
	return e, err
}

// ListEvents returns the most recent events of a network, newest first.
func (s *Store) ListEvents(ctx context.Context, networkID int64, limit int) ([]Event, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, network_id, device_id, kind, detail, at FROM events
		WHERE network_id = ? ORDER BY at DESC, id DESC LIMIT ?`, networkID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	events := []Event{}
	for rows.Next() {
		var e Event
		var at int64
		var deviceID sql.NullInt64
		if err := rows.Scan(&e.ID, &e.NetworkID, &deviceID, &e.Kind, &e.Detail, &at); err != nil {
			return nil, err
		}
		if deviceID.Valid {
			e.DeviceID = &deviceID.Int64
		}
		e.At = fromMS(at)
		events = append(events, e)
	}
	return events, rows.Err()
}
