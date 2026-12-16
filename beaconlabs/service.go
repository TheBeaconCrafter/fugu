package beaconlabs

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"math"
	"net"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/go-sql-driver/mysql"
	"github.com/pufferpanel/pufferpanel/v3"
	"github.com/pufferpanel/pufferpanel/v3/models"
	"gorm.io/gorm"
)

// Defaults for a fresh (not yet saved) settings row.
const (
	DefaultPluginDir = "plugins/BeaconLabsVelocity"
	DefaultLogFile   = "logs/latest.log"
)

// DBTLSModes accepted for the MariaDB connection.
var DBTLSModes = []string{"false", "true", "skip-verify", "preferred"}

// Settings is the API view of models.BeaconLabsSettings. The database
// password is write-only: only PasswordSet is ever returned.
type Settings struct {
	Enabled      bool       `json:"enabled"`
	ReadOnly     bool       `json:"readOnly"`
	ProxyServers []string   `json:"proxyServers"`
	PluginDir    string     `json:"pluginDir"`
	LogFile      string     `json:"logFile"`
	Database     DBSettings `json:"database"`
}

// DBSettings is the database part of Settings.
type DBSettings struct {
	Driver      string `json:"driver"`
	Host        string `json:"host"`
	Port        int    `json:"port"`
	Name        string `json:"name"`
	User        string `json:"user"`
	TLS         string `json:"tls"`
	PasswordSet bool   `json:"passwordSet"`
}

// SettingsUpdate is a partial update; nil fields are left unchanged.
type SettingsUpdate struct {
	Enabled      *bool     `json:"enabled,omitempty"`
	ReadOnly     *bool     `json:"readOnly,omitempty"`
	ProxyServers *[]string `json:"proxyServers,omitempty"`
	PluginDir    *string   `json:"pluginDir,omitempty"`
	LogFile      *string   `json:"logFile,omitempty"`
	Database     *DBUpdate `json:"database,omitempty"`
}

// DBUpdate is a partial update of the database settings. Password is
// write-only: omit it to keep the stored one, set ClearPassword to remove it.
type DBUpdate struct {
	Host          *string `json:"host,omitempty"`
	Port          *int    `json:"port,omitempty"`
	Name          *string `json:"name,omitempty"`
	User          *string `json:"user,omitempty"`
	TLS           *string `json:"tls,omitempty"`
	Password      *string `json:"password,omitempty"`
	ClearPassword bool    `json:"clearPassword,omitempty"`
}

// DefaultSettings returns the row used before anything was saved.
func DefaultSettings() *models.BeaconLabsSettings {
	return &models.BeaconLabsSettings{
		ID:        1,
		ReadOnly:  true,
		PluginDir: DefaultPluginDir,
		LogFile:   DefaultLogFile,
		DBDriver:  DialectMySQL,
		DBPort:    3306,
		DBTLS:     "false",
	}
}

// LoadSettings reads the settings row (or the defaults).
func LoadSettings(db *gorm.DB) (*models.BeaconLabsSettings, error) {
	s := &models.BeaconLabsSettings{}
	err := db.Where("id = ?", 1).Limit(1).Find(s).Error
	if err != nil {
		return nil, err
	}
	if s.ID == 0 {
		return DefaultSettings(), nil
	}
	if s.PluginDir == "" {
		s.PluginDir = DefaultPluginDir
	}
	if s.LogFile == "" {
		s.LogFile = DefaultLogFile
	}
	if s.DBDriver == "" {
		s.DBDriver = DialectMySQL
	}
	return s, nil
}

// ProxyServerList splits the stored identifier list.
func ProxyServerList(s *models.BeaconLabsSettings) []string {
	out := []string{}
	for _, v := range strings.Split(s.ProxyServers, ",") {
		if v = strings.TrimSpace(v); v != "" {
			out = append(out, v)
		}
	}
	return out
}

// ToView converts the stored row into its API view.
func ToView(s *models.BeaconLabsSettings) Settings {
	return Settings{
		Enabled:      s.Enabled,
		ReadOnly:     s.ReadOnly,
		ProxyServers: ProxyServerList(s),
		PluginDir:    s.PluginDir,
		LogFile:      s.LogFile,
		Database: DBSettings{
			Driver:      s.DBDriver,
			Host:        s.DBHost,
			Port:        s.DBPort,
			Name:        s.DBName,
			User:        s.DBUser,
			TLS:         s.DBTLS,
			PasswordSet: s.DBPassword != "",
		},
	}
}

var (
	serverIDRe = regexp.MustCompile(`^[A-Za-z0-9_\-]{1,64}$`)
	dbHostRe   = regexp.MustCompile(`^[A-Za-z0-9._\-:\[\]%]{1,255}$`)
	dbNameRe   = regexp.MustCompile(`^[A-Za-z0-9_$\-]{1,64}$`)
)

func invalid(msg string) error {
	return pufferpanel.CreateError(ErrInvalidSettings.Message+": "+msg, ErrInvalidSettings.Code)
}

func validUser(u string) bool {
	if len(u) > 80 {
		return false
	}
	for _, r := range u {
		if unicode.IsControl(r) {
			return false
		}
	}
	return true
}

// ApplyUpdate validates an update and applies it to s. serverExists checks a
// Fugu server identifier; key seals the password.
func ApplyUpdate(s *models.BeaconLabsSettings, u SettingsUpdate, serverExists func(string) bool, key []byte) error {
	if u.Enabled != nil {
		s.Enabled = *u.Enabled
	}
	if u.ReadOnly != nil {
		s.ReadOnly = *u.ReadOnly
	}
	if u.ProxyServers != nil {
		seen := map[string]bool{}
		list := []string{}
		for _, id := range *u.ProxyServers {
			id = strings.TrimSpace(id)
			if !serverIDRe.MatchString(id) {
				return invalid("invalid server identifier " + strconv.Quote(id))
			}
			if seen[id] {
				continue
			}
			if serverExists != nil && !serverExists(id) {
				return invalid("server " + id + " does not exist")
			}
			seen[id] = true
			list = append(list, id)
		}
		if len(list) > 32 {
			return invalid("too many proxy servers")
		}
		s.ProxyServers = strings.Join(list, ",")
	}
	if u.PluginDir != nil {
		p, err := CleanRelativePath(*u.PluginDir)
		if err != nil {
			return invalid("pluginDir must be a relative path inside the server folder")
		}
		s.PluginDir = p
	}
	if u.LogFile != nil {
		p, err := CleanRelativePath(*u.LogFile)
		if err != nil {
			return invalid("logFile must be a relative path inside the server folder")
		}
		s.LogFile = p
	}
	if d := u.Database; d != nil {
		prevHost := s.DBHost
		prevPort := s.DBPort
		prevTLS := s.DBTLS
		hasPrevPassword := s.DBPassword != ""

		newHost := s.DBHost
		newPort := s.DBPort
		newTLS := s.DBTLS
		newName := s.DBName
		newUser := s.DBUser

		if d.Host != nil {
			h := strings.TrimSpace(*d.Host)
			if h != "" && !dbHostRe.MatchString(h) {
				return invalid("invalid database host")
			}
			newHost = h
		}
		if d.Port != nil {
			if *d.Port < 1 || *d.Port > 65535 {
				return invalid("database port must be between 1 and 65535")
			}
			newPort = *d.Port
		}
		if d.Name != nil {
			n := strings.TrimSpace(*d.Name)
			if n != "" && !dbNameRe.MatchString(n) {
				return invalid("invalid database name")
			}
			newName = n
		}
		if d.User != nil {
			if !validUser(*d.User) {
				return invalid("invalid database user")
			}
			newUser = *d.User
		}
		if d.TLS != nil {
			ok := false
			for _, m := range DBTLSModes {
				if m == *d.TLS {
					ok = true
				}
			}
			if !ok {
				return invalid("tls must be one of false, true, skip-verify, preferred")
			}
			newTLS = *d.TLS
		}

		// Prevent exfiltrating the stored write-only password by redirecting an already-configured
		// database to a different host/port or downgrading TLS without supplying a new password.
		if hasPrevPassword && prevHost != "" && !d.ClearPassword && d.Password == nil {
			if !strings.EqualFold(newHost, prevHost) || newPort != prevPort || dbTLSRank(newTLS) < dbTLSRank(prevTLS) {
				return invalid("changing database host, port, or lowering TLS requires supplying password or clearPassword")
			}
		}

		s.DBHost = newHost
		s.DBPort = newPort
		s.DBName = newName
		s.DBUser = newUser
		s.DBTLS = newTLS

		if d.ClearPassword {
			s.DBPassword = ""
		} else if d.Password != nil {
			if len(*d.Password) > 512 {
				return invalid("database password too long")
			}
			sealed, err := Seal(key, *d.Password)
			if err != nil {
				return err
			}
			s.DBPassword = sealed
		}
	}
	// only MariaDB/MySQL can be configured through the API: the plugin does
	// not support anything else and a SQLite path would point at panel files.
	s.DBDriver = DialectMySQL
	return nil
}

// dbTLSRank orders TLS modes by what they protect against an active attacker: only "true"
// verifies the server. "skip-verify" (no verification) and "preferred" (falls back to plain
// text) both let a man in the middle read the password, so they rank the same.
func dbTLSRank(mode string) int {
	switch mode {
	case "true":
		return 2
	case "preferred", "skip-verify":
		return 1
	default:
		return 0
	}
}

// SaveSettings stores the row.
func SaveSettings(db *gorm.DB, s *models.BeaconLabsSettings) error {
	s.ID = 1
	s.UpdatedAt = time.Now()
	return db.Save(s).Error
}

// DBConfigured reports whether enough is set to connect.
func DBConfigured(s *models.BeaconLabsSettings) bool {
	return s.DBHost != "" && s.DBName != "" && s.DBUser != ""
}

// MySQLDSN builds the go-sql-driver DSN for the settings.
func MySQLDSN(s *models.BeaconLabsSettings, password string) string {
	cfg := mysql.NewConfig()
	cfg.User = s.DBUser
	cfg.Passwd = password
	cfg.Net = "tcp"
	cfg.Addr = net.JoinHostPort(s.DBHost, strconv.Itoa(s.DBPort))
	cfg.DBName = s.DBName
	cfg.Timeout = 5 * time.Second
	cfg.ReadTimeout = 30 * time.Second
	cfg.WriteTimeout = 30 * time.Second
	cfg.AllowNativePasswords = true
	if s.DBTLS != "" && s.DBTLS != "false" {
		cfg.TLSConfig = s.DBTLS
	}
	return cfg.FormatDSN()
}

// Opener opens a Store for settings; tests replace it.
type Opener func(s *models.BeaconLabsSettings, password string) (*Store, error)

// OpenMySQL is the default Opener.
func OpenMySQL(s *models.BeaconLabsSettings, password string) (*Store, error) {
	db, err := sql.Open("mysql", MySQLDSN(s, password))
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(4)
	db.SetMaxIdleConns(2)
	db.SetConnMaxLifetime(10 * time.Minute)
	return NewStore(db, DialectMySQL), nil
}

// Manager caches the plugin database connection between requests.
type Manager struct {
	Open Opener
	// Key returns the secret key; nil means SecretKey.
	Key func() ([]byte, error)

	mu          sync.Mutex
	store       *Store
	fingerprint string
}

// DefaultManager is used by the API.
var DefaultManager = &Manager{}

func (m *Manager) key() ([]byte, error) {
	if m.Key != nil {
		return m.Key()
	}
	return SecretKey()
}

// SealKey returns the key used to seal secrets.
func (m *Manager) SealKey() ([]byte, error) {
	return m.key()
}

func fingerprint(s *models.BeaconLabsSettings) string {
	h := sha256.Sum256([]byte(strings.Join([]string{s.DBDriver, s.DBHost, strconv.Itoa(s.DBPort), s.DBName, s.DBUser, s.DBPassword, s.DBTLS}, "\x00")))
	return hex.EncodeToString(h[:])
}

// Password decrypts the stored database password.
func (m *Manager) Password(s *models.BeaconLabsSettings) (string, error) {
	if s.DBPassword == "" {
		return "", nil
	}
	key, err := m.key()
	if err != nil {
		return "", err
	}
	return Open(key, s.DBPassword)
}

// Store returns a (cached) connection for the settings.
func (m *Manager) Store(s *models.BeaconLabsSettings) (*Store, error) {
	if !DBConfigured(s) {
		return nil, ErrDBNotConfigured
	}
	fp := fingerprint(s)
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.store != nil && m.fingerprint == fp {
		return m.store, nil
	}
	if m.store != nil {
		_ = m.store.Close()
		m.store = nil
	}
	pw, err := m.Password(s)
	if err != nil {
		return nil, err
	}
	open := m.Open
	if open == nil {
		open = OpenMySQL
	}
	st, err := open(s, pw)
	if err != nil {
		return nil, err
	}
	m.store = st
	m.fingerprint = fp
	return st, nil
}

// Reset drops the cached connection (after settings changes).
func (m *Manager) Reset() {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.store != nil {
		_ = m.store.Close()
	}
	m.store = nil
	m.fingerprint = ""
	ResetPluginDirCache()
}

// TestResult is returned by TestConnection.
type TestResult struct {
	OK     bool            `json:"ok"`
	Error  string          `json:"error,omitempty"`
	Tables map[string]bool `json:"tables"`
}

// TestConnection opens a fresh connection with the given settings and
// reports which plugin tables exist. It never caches the connection.
func (m *Manager) TestConnection(ctx context.Context, s *models.BeaconLabsSettings) TestResult {
	res := TestResult{Tables: map[string]bool{}}
	if !DBConfigured(s) {
		res.Error = ErrDBNotConfigured.Message
		return res
	}
	pw, err := m.Password(s)
	if err != nil {
		res.Error = err.Error()
		return res
	}
	open := m.Open
	if open == nil {
		open = OpenMySQL
	}
	st, err := open(s, pw)
	if err != nil {
		res.Error = err.Error()
		return res
	}
	defer st.Close()
	if err = st.Ping(ctx); err != nil {
		res.Error = sanitizeDBError(err)
		return res
	}
	tables, err := st.Tables(ctx)
	if err != nil {
		res.Error = sanitizeDBError(err)
		return res
	}
	res.OK = true
	res.Tables = tables
	return res
}

// sanitizeDBError keeps driver errors but never echoes a DSN.
func sanitizeDBError(err error) string {
	var me *mysql.MySQLError
	if errors.As(err, &me) {
		return me.Error()
	}
	return err.Error()
}

// ResolveServer picks the proxy server: the requested one (which must be
// configured) or the first configured one.
func ResolveServer(s *models.BeaconLabsSettings, requested string) (string, error) {
	list := ProxyServerList(s)
	if requested != "" {
		for _, v := range list {
			if v == requested {
				return v, nil
			}
		}
		return "", ErrUnknownServer
	}
	if len(list) == 0 {
		return "", ErrNoProxyServer
	}
	return list[0], nil
}

// PluginFile joins the plugin data folder and a file name.
func PluginFile(s *models.BeaconLabsSettings, name string) string {
	dir := strings.TrimSuffix(s.PluginDir, "/")
	if dir == "" {
		dir = DefaultPluginDir
	}
	return dir + "/" + name
}

// CommandResult is returned for actions.
type CommandResult struct {
	Server  string   `json:"server"`
	Command string   `json:"command"`
	Output  []string `json:"output"`
}

// RunCommand sends a console command and collects console output produced
// within wait (0 = do not wait). Output may include unrelated console lines.
func RunCommand(gw Gateway, serverID, command string, wait time.Duration) (CommandResult, error) {
	res := CommandResult{Server: serverID, Command: command, Output: []string{}}
	var epoch int64
	if wait > 0 {
		// asking for output newer than "infinity" returns nothing but the current epoch
		_, e, err := gw.Console(serverID, math.MaxInt64)
		if err == nil {
			epoch = e
		} else {
			wait = 0
		}
	}
	if err := gw.SendCommand(serverID, command); err != nil {
		return res, err
	}
	if wait <= 0 {
		return res, nil
	}
	time.Sleep(wait)
	out, _, err := gw.Console(serverID, epoch)
	if err != nil {
		return res, nil
	}
	res.Output = CleanConsole(string(out))
	return res, nil
}
