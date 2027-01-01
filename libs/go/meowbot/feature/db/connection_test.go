package db

import (
	"context"
	"encoding/binary"
	"io"
	"net"
	"os"
	"strings"
	"testing"

	"libs/go/meowbot/util"

	"github.com/lib/pq"
	"github.com/stretchr/testify/require"
)

// Every value is made up. The plain runs either side of the special character
// are what would show up if a part of the password reached an error.
var awkward = map[string]string{
	"plain":          "Vk9qZt4m",
	"hash":           "Vk9q#Zt4m",
	"slash":          "Vk9q/Zt4m",
	"percent":        "Vk9q%Zt4m",
	"percent escape": "Vk9q%41Zt4m",
	"question mark":  "Vk9q?Zt4m",
	"at":             "Vk9q@Zt4m",
	"colon":          "Vk9q:Zt4m",
	"space":          "Vk9q Zt4m",
	"quotes":         `Vk9q'"\Zt4m`,
	"digits first":   "8675#Zt4m",
}

// clearDriverEnv stops the developer's shell changing what the driver reads.
func clearDriverEnv(t *testing.T) {
	t.Helper()
	for _, kv := range os.Environ() {
		if name, _, _ := strings.Cut(kv, "="); strings.HasPrefix(name, "PG") {
			t.Setenv(name, "")
			require.NoError(t, os.Unsetenv(name))
		}
	}
}

// connectSettings points InitDB at host:port, with nothing from the shell able
// to change what the driver does.
func connectSettings(t *testing.T, user, password, host, port string) {
	t.Helper()
	clearDriverEnv(t)
	t.Setenv("PGSSLMODE", "disable")
	t.Setenv("PGCONNECT_TIMEOUT", "5")

	prevCfg, prevDB := util.Cfg, DB
	t.Cleanup(func() { util.Cfg, DB = prevCfg, prevDB })
	util.Cfg.DatabaseURL = "set"
	util.Cfg.DatabaseUser, util.Cfg.DatabasePassword = user, password
	util.Cfg.DatabaseHost, util.Cfg.DatabasePort, util.Cfg.DatabaseName = host, port, "meows"
}

type login struct{ user, password, database string }

// fakePostgres asks for the password in clear text, so the test sees what the
// driver made of the connection string.
func fakePostgres(t *testing.T, address string, reject bool) (host, port string, logins <-chan login) {
	t.Helper()
	ln, err := net.Listen("tcp", address)
	if err != nil {
		t.Skipf("cannot listen on %s: %v", address, err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	seen := make(chan login, 10)
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go servePostgres(c, reject, seen)
		}
	}()
	host, port, err = net.SplitHostPort(ln.Addr().String())
	require.NoError(t, err)
	return host, port, seen
}

func servePostgres(c net.Conn, reject bool, seen chan<- login) {
	defer func() { _ = c.Close() }()
	read := func(n int) []byte {
		b := make([]byte, n)
		if _, err := io.ReadFull(c, b); err != nil {
			return nil
		}
		return b
	}
	message := func() (byte, []byte) {
		head := read(5)
		if head == nil {
			return 0, nil
		}
		return head[0], read(int(binary.BigEndian.Uint32(head[1:])) - 4)
	}
	send := func(kind byte, body string) {
		msg := binary.BigEndian.AppendUint32([]byte{kind}, uint32(len(body)+4))
		_, _ = c.Write(append(msg, body...))
	}

	head := read(4)
	if head == nil {
		return
	}
	startup := read(int(binary.BigEndian.Uint32(head)) - 4)
	if len(startup) < 4 {
		return
	}
	params := map[string]string{}
	fields := strings.Split(string(startup[4:]), "\x00")
	for i := 0; i+1 < len(fields); i += 2 {
		params[fields[i]] = fields[i+1]
	}

	send('R', "\x00\x00\x00\x03")
	kind, body := message()
	if kind != 'p' {
		return
	}
	seen <- login{params["user"], strings.TrimSuffix(string(body), "\x00"), params["database"]}
	if reject {
		send('E', "SFATAL\x00C28P01\x00Mpassword authentication failed\x00\x00")
		return
	}
	send('R', "\x00\x00\x00\x00")
	send('Z', "I")
	for {
		if kind, _ := message(); kind != 'Q' {
			return
		}
		send('I', "")
		send('Z', "I")
	}
}

func TestInitDBSendsCredentialsAsWritten(t *testing.T) {
	check := func(t *testing.T, address, user, password string) {
		host, port, logins := fakePostgres(t, address, false)
		if strings.Contains(host, ":") {
			host = "[" + host + "]"
		}
		connectSettings(t, user, password, host, port)
		require.NoError(t, InitDB(context.Background()))
		t.Cleanup(func() { _ = CloseDB() })
		require.Equal(t, login{user, password, "meows"}, <-logins)
	}

	for name, value := range awkward {
		t.Run("password with "+name, func(t *testing.T) { check(t, "127.0.0.1:0", "meower", value) })
		t.Run("user with "+name, func(t *testing.T) { check(t, "127.0.0.1:0", value, "Vk9qZt4m") })
	}
	t.Run("IPv6 host", func(t *testing.T) { check(t, "[::1]:0", "meower", "Vk9q#Zt4m") })
}

func TestInitDBErrorsHideThePassword(t *testing.T) {
	closedPort := func(t *testing.T) string {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		require.NoError(t, err)
		_, port, err := net.SplitHostPort(ln.Addr().String())
		require.NoError(t, err)
		require.NoError(t, ln.Close())
		return port
	}
	failures := map[string]func(t *testing.T, password string){
		"nothing listening": func(t *testing.T, password string) {
			connectSettings(t, "meower", password, "127.0.0.1", closedPort(t))
		},
		"login rejected": func(t *testing.T, password string) {
			host, port, _ := fakePostgres(t, "127.0.0.1:0", true)
			connectSettings(t, "meower", password, host, port)
		},
		"port is not a number": func(t *testing.T, password string) {
			connectSettings(t, "meower", password, "127.0.0.1", "nope")
		},
		"space in host": func(t *testing.T, password string) {
			connectSettings(t, "meower", password, "no such host", "5432")
		},
		"bad escape in database name": func(t *testing.T, password string) {
			connectSettings(t, "meower", password, "127.0.0.1", "5432")
			util.Cfg.DatabaseName = "meows%zz"
		},
	}

	for failure, arrange := range failures {
		for name, password := range awkward {
			t.Run(failure+", password with "+name, func(t *testing.T) {
				arrange(t, password)
				err := InitDB(context.Background())
				t.Cleanup(func() { _ = CloseDB() })
				require.Error(t, err)

				text := err.Error()
				for i := 0; i+4 <= len(password); i++ {
					require.NotContains(t, text, password[i:i+4])
				}
				require.NotContains(t, text, "postgres://")
				for _, want := range []string{util.Cfg.DatabaseHost, util.Cfg.DatabasePort, util.Cfg.DatabaseName} {
					require.Contains(t, text, want)
				}
			})
		}
	}
}

func TestInitDBErrorsHideCredentialsInOtherSettings(t *testing.T) {
	const secret = "Vk9qZt4m"
	for name, tc := range map[string]struct{ host, database string }{
		"option after the database name": {"127.0.0.1", "meows?password=" + secret},
		"credentials before the host":    {"meower:" + secret + "@127.0.0.1", "meows"},
	} {
		t.Run(name, func(t *testing.T) {
			connectSettings(t, "meower", "unused", tc.host, "1")
			util.Cfg.DatabaseName = tc.database
			err := InitDB(context.Background())
			t.Cleanup(func() { _ = CloseDB() })
			require.ErrorContains(t, err, `host "127.0.0.1", port "1", database "meows"`)
			require.NotContains(t, err.Error(), secret)
		})
	}
}

// The expected values are how these settings were read before the credentials
// were encoded, so a running deployment keeps connecting the same way.
func TestConnStringKeepsHowSettingsAreRead(t *testing.T) {
	clearDriverEnv(t)

	type read struct {
		user, password, host string
		port                 uint16
		database             string
		sslmode              pq.SSLMode
	}
	parts := func(password, host, port, name string) util.AppConfig {
		return util.AppConfig{
			DatabaseURL: "jdbc:postgresql://ignored:1/ignored", DatabaseUser: "meower", DatabasePassword: password,
			DatabaseHost: host, DatabasePort: port, DatabaseName: name,
		}
	}
	for name, tc := range map[string]struct {
		cfg  util.AppConfig
		env  string
		want read
	}{
		"DatabaseURL empty": {
			cfg:  util.AppConfig{DatabaseUser: "unused", DatabasePassword: "unused", DatabaseHost: "unused"},
			want: read{"default_user", "default_password", "127.0.0.1", 5432, "meowbot", pq.SSLModeDisable},
		},
		"host name": {
			cfg:  parts("Vk9qZt4m", "db.example.invalid", "6432", "meows"),
			want: read{"meower", "Vk9qZt4m", "db.example.invalid", 6432, "meows", ""},
		},
		"sslmode from the environment": {
			cfg:  parts("Vk9qZt4m", "db.example.invalid", "5432", "meows"),
			env:  "verify-full",
			want: read{"meower", "Vk9qZt4m", "db.example.invalid", 5432, "meows", pq.SSLModeVerifyFull},
		},
		"option after the database name": {
			cfg:  parts("Vk9qZt4m", "db.example.invalid", "5432", "meows?sslmode=disable"),
			want: read{"meower", "Vk9qZt4m", "db.example.invalid", 5432, "meows", pq.SSLModeDisable},
		},
		"bracketed IPv6 host": {
			cfg:  parts("Vk9qZt4m", "[2001:db8::1]", "5432", "meows"),
			want: read{"meower", "Vk9qZt4m", "2001:db8::1", 5432, "meows", ""},
		},
		// The driver takes the whole of it as a host name, which then fails to
		// resolve. Bracketing is what works.
		"unbracketed IPv6 host": {
			cfg:  parts("Vk9qZt4m", "2001:db8::1", "5432", "meows"),
			want: read{"meower", "Vk9qZt4m", "2001:db8::1:5432", 5432, "meows", ""},
		},
		"empty port": {
			cfg:  parts("Vk9qZt4m", "db.example.invalid", "", "meows"),
			want: read{"meower", "Vk9qZt4m", "db.example.invalid", 5432, "meows", ""},
		},
		"punctuation that already worked": {
			cfg:  parts("a:b@c!$&'()*+,;=-._~", "db.example.invalid", "5432", "meows"),
			want: read{"meower", "a:b@c!$&'()*+,;=-._~", "db.example.invalid", 5432, "meows", ""},
		},
		"empty password": {
			cfg:  parts("", "db.example.invalid", "5432", "meows"),
			want: read{"meower", "", "db.example.invalid", 5432, "meows", ""},
		},
	} {
		t.Run(name, func(t *testing.T) {
			if tc.env != "" {
				t.Setenv("PGSSLMODE", tc.env)
			}
			connStr, _ := connString(tc.cfg)
			got, err := pq.NewConfig(connStr)
			require.NoError(t, err)
			require.Equal(t, tc.want, read{got.User, got.Password, got.Host, got.Port, got.Database, got.SSLMode})
		})
	}
}
