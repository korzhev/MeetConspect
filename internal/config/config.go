package config

import (
	"encoding/json"
	"errors"
	"flag"
	"io"
	"net"
	"net/netip"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

const (
	ServerPath           = "cmd/server/config.json"
	defaultAddress       = "127.0.0.1:3000"
	defaultUploadBytes   = 25 * 1024 * 1024
	upperUploadByteLimit = 256 * 1024 * 1024
)

type Provider struct {
	Provider       string `json:"provider"`
	TimeoutSeconds int    `json:"timeout"`
}

func (p Provider) Timeout() time.Duration {
	return time.Duration(p.TimeoutSeconds) * time.Second
}

type Server struct {
	Address             string   `json:"server_address"`
	DBDSN               string   `json:"db_dsn"`
	LogLevel            string   `json:"log_level"`
	MaxUploadBytes      int64    `json:"max_upload_bytes"`
	ConcurrentUploads   int      `json:"concurrent_uploads"`
	Workers             int      `json:"workers"`
	RequestSeconds      int      `json:"request_timeout_seconds"`
	DrainSeconds        int      `json:"drain_timeout_seconds"`
	FinalizationSeconds int      `json:"finalization_timeout_seconds"`
	PollMilliseconds    int      `json:"poll_interval_milliseconds"`
	Speech              Provider `json:"s2t"`
	LLM                 Provider `json:"llm"`
}

func LoadServer(path string) (Server, error) {
	settings := Server{
		Address: defaultAddress, LogLevel: "info", MaxUploadBytes: defaultUploadBytes,
		ConcurrentUploads: 4, Workers: 2, RequestSeconds: 90, DrainSeconds: 20,
		FinalizationSeconds: 5, PollMilliseconds: 500,
		Speech: Provider{Provider: "mock", TimeoutSeconds: 60},
		LLM:    Provider{Provider: "mock", TimeoutSeconds: 60},
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return Server{}, err
	}
	if err := json.Unmarshal(data, &settings); err != nil {
		return Server{}, errors.New("invalid server configuration JSON")
	}
	return settings, settings.validate()
}

func (s Server) validate() error {
	host, port, err := net.SplitHostPort(s.Address)
	portNumber, portErr := strconv.ParseUint(port, 10, 16)
	if err != nil || portErr != nil || portNumber == 0 || !loopbackIP(host) {
		return errors.New("server_address must use a loopback IP and a valid port")
	}
	if strings.TrimSpace(s.DBDSN) == "" {
		return errors.New("db_dsn is required")
	}
	switch s.LogLevel {
	case "debug", "info", "warn", "error":
	default:
		return errors.New("invalid log_level")
	}
	if s.MaxUploadBytes < 1 || s.MaxUploadBytes > upperUploadByteLimit {
		return errors.New("max_upload_bytes must be between 1 and 268435456")
	}
	if s.ConcurrentUploads < 1 || s.ConcurrentUploads > 64 {
		return errors.New("concurrent_uploads must be between 1 and 64")
	}
	if s.Workers < 1 || s.Workers > 128 {
		return errors.New("workers must be between 1 and 128")
	}
	if !validSeconds(s.RequestSeconds) || !validSeconds(s.DrainSeconds) ||
		!validSeconds(s.FinalizationSeconds) || s.PollMilliseconds < 1 || s.PollMilliseconds > 60000 {
		return errors.New("invalid request, shutdown, or polling interval")
	}
	if s.Speech.Provider != "mock" || s.LLM.Provider != "mock" {
		return errors.New("unsupported speech or LLM provider")
	}
	if !validSeconds(s.Speech.TimeoutSeconds) || !validSeconds(s.LLM.TimeoutSeconds) {
		return errors.New("invalid provider timeout")
	}
	return nil
}

func validSeconds(seconds int) bool {
	return seconds >= 1 && seconds <= 3600
}

func loopbackIP(host string) bool {
	ip, err := netip.ParseAddr(host)
	return err == nil && ip.Zone() == "" && ip.Unmap().IsLoopback()
}

type CLI struct {
	UserID         string
	ServerURL      string
	MaxUploadBytes int64
	RequestTimeout time.Duration
}

func ParseCLI(args []string) (CLI, []string, error) {
	serverURL := os.Getenv("MEETCONSPECT_SERVER_URL")
	if serverURL == "" {
		serverURL = "http://" + defaultAddress
	}
	settings := CLI{UserID: os.Getenv("MEETCONSPECT_USER_ID"), ServerURL: serverURL}
	flags := flag.NewFlagSet("meetconspect", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	flags.StringVar(&settings.UserID, "user-id", settings.UserID, "user ID")
	flags.StringVar(&settings.ServerURL, "server-url", settings.ServerURL, "server URL")
	flags.Int64Var(&settings.MaxUploadBytes, "max-upload-bytes", defaultUploadBytes, "upload size limit in bytes")
	flags.DurationVar(&settings.RequestTimeout, "timeout", 90*time.Second, "command timeout")
	if err := flags.Parse(args); err != nil {
		return CLI{}, nil, err
	}
	if !ValidUserID(settings.UserID) {
		return CLI{}, nil, errors.New("provide a valid user ID with --user-id or MEETCONSPECT_USER_ID")
	}
	endpoint, err := url.Parse(settings.ServerURL)
	if err != nil || endpoint.Scheme != "http" || endpoint.User != nil ||
		(endpoint.Hostname() != "localhost" && !loopbackIP(endpoint.Hostname())) ||
		(endpoint.Path != "" && endpoint.Path != "/") || endpoint.RawQuery != "" ||
		endpoint.Fragment != "" || endpoint.ForceQuery {
		return CLI{}, nil, errors.New("server URL must be a loopback HTTP address")
	}
	settings.ServerURL = strings.TrimSuffix(settings.ServerURL, "/")
	if settings.MaxUploadBytes < 1 || settings.MaxUploadBytes > upperUploadByteLimit ||
		settings.RequestTimeout <= 0 || settings.RequestTimeout > time.Hour {
		return CLI{}, nil, errors.New("invalid upload size or command timeout")
	}
	return settings, flags.Args(), nil
}

func ValidUserID(value string) bool {
	if len(value) < 1 || len(value) > 64 {
		return false
	}
	for _, char := range value {
		if !(char >= 'a' && char <= 'z' || char >= 'A' && char <= 'Z' ||
			char >= '0' && char <= '9' || char == '_' || char == '-' || char == '.') {
			return false
		}
	}
	return true
}
