package Services

import (
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"

	"cuento-backend/config"
)

func TestMysqlClientArgs_PasswordNotInArguments(t *testing.T) {
	t.Parallel()
	cfg := &config.DBConfig{Host: "db", Port: "3306", User: "f3", Password: "s3cret-pw", Name: "f3"}
	got := mysqlClientArgs(cfg, "/tmp/opt.cnf", []string{"--single-transaction", "f3"})
	want := []string{"--defaults-extra-file=/tmp/opt.cnf", "-h", "db", "-P", "3306", "-u", "f3", "--single-transaction", "f3"}
	if !slices.Equal(got, want) {
		t.Errorf("args = %v, want %v", got, want)
	}
	for _, a := range got {
		if strings.Contains(a, "s3cret-pw") {
			t.Errorf("the password is visible in argument %q", a)
		}
	}
}

func TestClientOptions_QuotesThePassword(t *testing.T) {
	t.Parallel()
	tests := []struct {
		password, want string
	}{
		{"plain", "[client]\npassword=\"plain\"\n"},
		{`a"b\c#d $x`, "[client]\npassword=\"a\\\"b\\\\c#d $x\"\n"},
	}
	for _, tt := range tests {
		if got := clientOptions(tt.password); got != tt.want {
			t.Errorf("clientOptions(%q) = %q, want %q", tt.password, got, tt.want)
		}
	}
}

func TestWriteClientOptionFile_PrivateToTheUser(t *testing.T) {
	t.Parallel()
	path, err := writeClientOptionFile("pw")
	if err != nil {
		t.Fatal(err)
	}
	defer os.Remove(path)
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Errorf("option file mode = %o, want 600", perm)
	}
	content, _ := os.ReadFile(path)
	if string(content) != clientOptions("pw") {
		t.Errorf("option file = %q", content)
	}
}

// Runs the real client against the database in the DB_* environment, where mysqldump exists
// (the app container: build with GOOS=linux go test -c and run it there).
func TestMysqldumpConfig_RealServer(t *testing.T) {
	if _, err := exec.LookPath("mysqldump"); err != nil || os.Getenv("DB_NAME") == "" {
		t.Skip("needs mysqldump and DB_* settings")
	}
	var out strings.Builder
	if err := MysqldumpConfig(config.LoadDBConfig(), &out); err != nil {
		t.Fatalf("MysqldumpConfig: %v", err)
	}
	if !strings.Contains(out.String(), "CREATE TABLE") {
		t.Errorf("the dump has no CREATE TABLE; it starts %.200q", out.String())
	}
}

// Runs the real mysql client against the database in the DB_* environment. --sandbox must stop a
// dump from running shell commands, and plain SQL must still run.
func TestMysqlLoadConfig_RealServer(t *testing.T) {
	if _, err := exec.LookPath("mysql"); err != nil || os.Getenv("DB_NAME") == "" {
		t.Skip("needs mysql and DB_* settings")
	}
	cfg := config.LoadDBConfig()
	if err := MysqlLoadConfig(cfg, []string{"--sandbox"}, strings.NewReader("SELECT 1;\n")); err != nil {
		t.Fatalf("plain SQL: %v", err)
	}
	marker := t.TempDir() + "/ran"
	err := MysqlLoadConfig(cfg, []string{"--sandbox"}, strings.NewReader("\\! touch "+marker+"\n"))
	if err == nil {
		t.Error("a shell command in sandbox mode did not fail")
	}
	if _, statErr := os.Stat(marker); statErr == nil {
		t.Error("the shell command ran despite --sandbox")
	}
}
