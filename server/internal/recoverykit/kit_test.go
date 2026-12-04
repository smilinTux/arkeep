package recoverykit

import (
	"bytes"
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"filippo.io/age"
	"gorm.io/gorm"

	"github.com/arkeep-io/arkeep/server/internal/db"
	"github.com/arkeep-io/arkeep/server/internal/db/dbtest"
	"github.com/arkeep-io/arkeep/server/internal/repositories"
	"github.com/arkeep-io/arkeep/server/internal/selfbackup"
)

// Fake values only. Each is distinctive so a test can prove it is absent.
const (
	testAccessKey   = "TEST-ACCESS-KEY-ID-not-real"
	testSecretKey   = "TEST-SECRET-ACCESS-KEY-not-real"
	testSFTPPrivKey = "TEST-PRIVATE-KEY-not-real"
	testRepoPass    = "test-repo-password-s3"
	testLocalPass   = "test repo password 'quoted'"
	testServerKey   = "test-server-key-0123456789abcdef"
	testPassphrase  = "correct horse battery staple"
)

func TestMain(m *testing.M) {
	// TestEncrypt_DefaultWorkFactor covers age's default once.
	testWorkFactor = 10
	os.Exit(m.Run())
}

func TestEncrypt_DefaultWorkFactor(t *testing.T) {
	testWorkFactor = 0
	defer func() { testWorkFactor = 10 }()
	file, err := Encrypt([]byte("x"), testPassphrase, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if got, err := Decrypt(file, testPassphrase); err != nil || string(got) != "x" {
		t.Fatalf("Decrypt = %q, %v", got, err)
	}
}

type fixture struct {
	src   Source
	gdb   *gorm.DB
	store *Store
	s3    *db.Destination
	local *db.Destination
	sftp  *db.Destination
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	if err := db.InitEncryption(bytes.Repeat([]byte("k"), 32)); err != nil {
		t.Fatal(err)
	}
	gdb := dbtest.New(t)
	ctx := context.Background()
	f := &fixture{gdb: gdb, store: NewStore(gdb), src: Source{
		Destinations: repositories.NewDestinationRepository(gdb),
		Settings:     repositories.NewSettingsRepository(gdb),
		SecretKey:    testServerKey,
		Version:      "v-test",
		Driver:       selfbackup.DriverSQLite,
	}}
	f.s3 = &db.Destination{
		Name: "Offsite", Type: "s3", Enabled: true,
		Config:       `{"endpoint":"s3.example.com","bucket":"example-bucket","region":"eu-example-1"}`,
		Credentials:  db.EncryptedString(`{"access_key":"` + testAccessKey + `","secret_key":"` + testSecretKey + `"}`),
		RepoPassword: db.EncryptedString(testRepoPass),
	}
	f.local = &db.Destination{
		Name: "attic", Type: "local", Enabled: true,
		Config:       `{"path":"/srv/backups/repo"}`,
		RepoPassword: db.EncryptedString(testLocalPass),
	}
	f.sftp = &db.Destination{
		Name: "Nas", Type: "sftp", Enabled: false,
		Config:      `{"host":"nas.example.com","user":"backup","path":"/repo"}`,
		Credentials: db.EncryptedString(`{"private_key":"` + testSFTPPrivKey + `"}`),
	}
	for _, d := range []*db.Destination{f.s3, f.local, f.sftp} {
		if err := f.src.Destinations.Create(ctx, d); err != nil {
			t.Fatalf("create %s: %v", d.Name, err)
		}
	}
	// Enabled has a database default of true, so false is set by an update.
	f.sftp.Enabled = false
	if err := f.src.Destinations.Update(ctx, f.sftp); err != nil {
		t.Fatal(err)
	}
	return f
}

func TestBuild_ContentsAndCredentialNamesOnly(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	if _, err := selfbackup.SaveSettings(ctx, f.src.Settings, selfbackup.Settings{
		Enabled: true, DestinationID: &f.local.ID, Schedule: "0 3 * * *", KeepLast: 5,
	}, time.Now()); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 3, 4, 5, 6, 7, 0, time.UTC)
	k, err := Build(ctx, f.src, "admin@example.com", now)
	if err != nil {
		t.Fatal(err)
	}

	if k.SecretKey != testServerKey || k.GeneratedBy != "admin@example.com" || !k.GeneratedAt.Equal(now) {
		t.Errorf("kit header = %+v", k)
	}
	if k.SelfBackup == nil || k.SelfBackup.DestinationName != "attic" || k.SelfBackup.Tag != selfbackup.SnapshotTag || k.SelfBackup.Driver != "sqlite" {
		t.Errorf("self backup = %+v", k.SelfBackup)
	}
	if len(k.Destinations) != 3 || k.Destinations[0].Name != "attic" || k.Destinations[1].Name != "Nas" || k.Destinations[2].Name != "Offsite" {
		t.Fatalf("destinations not sorted by name: %+v", k.Destinations)
	}

	s3 := k.Destinations[2]
	if s3.RepoPassword != testRepoPass || !strings.Contains(s3.Repository, "example-bucket") {
		t.Errorf("s3 = %+v", s3)
	}
	if s3.Env["AWS_DEFAULT_REGION"] != "eu-example-1" {
		t.Errorf("s3 env = %v, want the region", s3.Env)
	}
	if strings.Join(s3.CredentialEnv, ",") != "AWS_ACCESS_KEY_ID,AWS_SECRET_ACCESS_KEY" {
		t.Errorf("s3 credential names = %v", s3.CredentialEnv)
	}

	sftp := k.Destinations[1]
	if sftp.RepoPassword != "" || sftp.Enabled {
		t.Errorf("sftp = %+v", sftp)
	}
	if _, ok := sftp.Env["RCLONE_CONFIG_ARKEEPSFTP_KEY_PEM"]; ok {
		t.Error("the SFTP private key is in Env")
	}
	if len(sftp.CredentialEnv) != 1 || !strings.Contains(sftp.CredentialEnv[0], "KEY_PEM") {
		t.Errorf("sftp credential names = %v", sftp.CredentialEnv)
	}

	// Rendered, the kit has the repository passwords and the server key but
	// no storage credential value.
	doc := string(Render(k))
	for _, want := range []string{testRepoPass, testServerKey, "restic snapshots", "restic dump --tag arkeep:server-self-backup latest /arkeep-server.tar.age > arkeep-server.tar.age",
		"age -d -i arkeep-server-keys.txt -o arkeep-server.tar arkeep-server.tar.age", "tar -x -f arkeep-server.tar -C arkeep-restore",
		"set -eu", "trap 'rm -f arkeep-server.tar.age arkeep-server.tar' EXIT",
		"OWNER=arkeep:arkeep ", "if [ \"$(id -u)\" = 0 ]; then\n  chown -R \"$OWNER\" \"$DATA\"\n  chown \"$OWNER\" \"$DIR\" \"$DB\"\nfi",
		"docker volume inspect <volume> -f '{{.Mountpoint}}'", "docker service scale <service>=0", "OWNER=100:101", "root_squash",
		"DIR=$(dirname \"$DB\")", "mkdir -p \"$DATA\" \"$DIR\"", "ARKEEP_AGENT_SECRET", `'test repo password '\''quoted'\'''`, "Repository password: unknown"} {
		if !strings.Contains(doc, want) {
			t.Errorf("rendered kit lacks %q", want)
		}
	}
	for _, secret := range []string{testAccessKey, testSecretKey, testSFTPPrivKey} {
		if strings.Contains(doc, secret) {
			t.Errorf("rendered kit contains a storage credential")
		}
	}
	checkChownUsesOwner(t, doc)
	// No pipeline: a pipe hides the failure of all but its last command, so
	// a broken dump or decryption would go unnoticed.
	for _, line := range strings.Split(doc, "\n") {
		if strings.Contains(line, "| age") || strings.Contains(line, "| tar") {
			t.Errorf("the kit pipes into age or tar: %q", line)
		}
	}
	if strings.ContainsAny(doc, "\u2013\u2014") {
		t.Error("rendered kit contains an en or em dash")
	}
}

// checkChownUsesOwner fails when a chown in the kit names a user instead of
// $OWNER: a Docker host has no arkeep user, and under set -eu the block would
// stop after cp had left root-owned files the container cannot write.
func checkChownUsesOwner(t *testing.T, doc string) {
	t.Helper()
	n := 0
	for _, line := range strings.Split(doc, "\n") {
		if !strings.HasPrefix(strings.TrimSpace(line), "chown") {
			continue
		}
		n++
		if strings.Contains(line, "arkeep:arkeep") || !strings.Contains(line, `"$OWNER"`) {
			t.Errorf("chown does not use $OWNER: %q", line)
		}
	}
	if n == 0 {
		t.Error("the kit has no chown")
	}
}

func TestRender_PostgresRestoresAsTheAppRole(t *testing.T) {
	k := Kit{SecretKey: testServerKey, ArchiveKeys: "AGE-SECRET-KEY-1TEST\n", SelfBackup: &SelfBackup{
		Enabled: true, DestinationName: "d", Driver: selfbackup.DriverPostgres, Tag: selfbackup.SnapshotTag, Filename: "arkeep-server.tar.age",
	}}
	doc := string(Render(k))
	for _, want := range []string{
		"APP_ROLE=arkeep ", "PGDB=arkeep ", "OWNER=arkeep:arkeep ",
		`$PG createdb -O "$APP_ROLE" "$PGDB"`,
		`  0) $PG dropdb "$PGDB" ;;`,
		`  *) echo "database $PGDB already holds $N tables or views: restore into an empty one" >&2`,
		`     echo "if they are only the schema a briefly started server created, drop it by hand ($PG dropdb $PGDB) and run this again" >&2; exit 1 ;;`,
		`# tables, partitioned tables, views, materialized views and foreign tables outside the system schemas; large objects are not counted (the server keeps none)`,
		`N=$($PG psql -XtAq -d "$PGDB" -c "SELECT count(*) FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace WHERE c.relkind IN ('r', 'p', 'v', 'm', 'f') AND n.nspname <> 'information_schema' AND n.nspname !~ '^pg_'" 2>/dev/null || true)`,
		`$PG pg_restore --no-owner --role="$APP_ROLE" --dbname "$PGDB" < arkeep-restore/arkeep-server/arkeep.pgdump`,
		"docker exec -i -e PGUSER=<superuser>",
		"DIR=$(dirname \"$DATA\")",
	} {
		if !strings.Contains(doc, want) {
			t.Errorf("rendered kit lacks %q", want)
		}
	}
	if strings.Contains(doc, "DB=/var/lib/arkeep/arkeep.db") {
		t.Error("a PostgreSQL kit sets the SQLite path")
	}
	checkChownUsesOwner(t, doc)
	if strings.ContainsAny(doc, "\u2013\u2014") {
		t.Error("rendered kit contains an en or em dash")
	}
}

func TestBuild_WithoutSelfBackup(t *testing.T) {
	f := newFixture(t)
	k, err := Build(context.Background(), f.src, "a", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if k.SelfBackup != nil {
		t.Errorf("self backup = %+v, want nil", k.SelfBackup)
	}
	if !strings.Contains(string(Render(k)), "self-backup is not configured") {
		t.Error("render does not say the self-backup is missing")
	}
}

func TestValidatePassphrase(t *testing.T) {
	tests := []struct {
		p  string
		ok bool
	}{
		{"", false},
		{"short pass", false},
		{"aaaaaaaaaaaaaaaaaaaa", false},
		{"abababababababababab", false},
		{" leading space passphrase", false},
		{testPassphrase, true},
		{"ünïcödé pässphräse wörks", true},
	}
	for _, tt := range tests {
		err := ValidatePassphrase(tt.p)
		if (err == nil) != tt.ok {
			t.Errorf("ValidatePassphrase(len %d) = %v, want ok=%v", len(tt.p), err, tt.ok)
		}
		if err != nil && !errors.Is(err, ErrWeakPassphrase) {
			t.Errorf("error %v does not wrap ErrWeakPassphrase", err)
		}
	}
}

func TestEncrypt_RoundTripAndFormat(t *testing.T) {
	plain := []byte("# kit\nsecret line\n")
	at := time.Date(2026, 3, 4, 5, 6, 7, 0, time.UTC)
	file, err := Encrypt(plain, testPassphrase, at)
	if err != nil {
		t.Fatal(err)
	}
	s := string(file)
	if bytes.Contains(file, []byte("secret line")) {
		t.Fatal("plaintext visible in the file")
	}
	if !strings.Contains(s, "age -d") || !strings.Contains(s, "2026-03-04 05:06 UTC") {
		t.Errorf("header lacks the decrypt command or date:\n%s", s[:strings.Index(s, BeginMarker)])
	}
	if !strings.Contains(s, "\n"+BeginMarker+"\n") || !strings.HasSuffix(s, "-----END AGE ENCRYPTED FILE-----\n") {
		t.Error("the file does not end with one armored age block")
	}

	got, err := Decrypt(file, testPassphrase)
	if err != nil || !bytes.Equal(got, plain) {
		t.Fatalf("Decrypt = %q, %v", got, err)
	}
	if _, err := Decrypt(file, "a different passphrase entirely"); err == nil {
		t.Error("decrypted with the wrong passphrase")
	}
	if _, err := Encrypt(plain, "weak", at); !errors.Is(err, ErrWeakPassphrase) {
		t.Errorf("Encrypt with a weak passphrase = %v", err)
	}
}

// export runs Export and commits it the way the API does.
func (f *fixture) export(t *testing.T, now time.Time) []byte {
	t.Helper()
	file, _, rec, err := Export(context.Background(), f.src, "admin@example.com", testPassphrase, now)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.store.CommitExport(context.Background(), &db.AuditLog{Action: "recovery_kit.export", UserEmail: "admin@example.com"}, rec); err != nil {
		t.Fatal(err)
	}
	return file
}

func TestExportAndStaleness(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()

	st, err := LoadStatus(ctx, f.src)
	if err != nil || st.Generated || st.Stale {
		t.Fatalf("status before export = %+v, %v", st, err)
	}

	if _, _, _, err := Export(ctx, f.src, "admin@example.com", "weak", time.Now()); !errors.Is(err, ErrWeakPassphrase) {
		t.Fatalf("Export with a weak passphrase = %v", err)
	}

	now := time.Date(2026, 3, 4, 5, 6, 7, 0, time.UTC)
	file, name, rec, err := Export(ctx, f.src, "admin@example.com", testPassphrase, now)
	if err != nil {
		t.Fatal(err)
	}
	if name != "arkeep-recovery-kit-2026-03-04.txt" {
		t.Errorf("name = %q", name)
	}
	doc, err := Decrypt(file, testPassphrase)
	if err != nil || !bytes.Contains(doc, []byte(testRepoPass)) {
		t.Fatalf("exported kit does not decrypt to the kit: %v", err)
	}
	// Export alone records nothing: only a committed export counts.
	if st, _ := LoadStatus(ctx, f.src); st.Generated {
		t.Fatal("an uncommitted export was recorded")
	}
	if err := f.store.CommitExport(ctx, &db.AuditLog{Action: "recovery_kit.export"}, rec); err != nil {
		t.Fatal(err)
	}

	st, err = LoadStatus(ctx, f.src)
	if err != nil || !st.Generated || st.Stale || st.GeneratedBy != "admin@example.com" || !st.GeneratedAt.Equal(now) {
		t.Fatalf("status after export = %+v, %v", st, err)
	}

	// Renaming a destination does not change what the kit opens.
	f.local.Name = "attic renamed"
	if err := f.src.Destinations.Update(ctx, f.local); err != nil {
		t.Fatal(err)
	}
	if st, _ := LoadStatus(ctx, f.src); st.Stale {
		t.Error("a rename made the kit stale")
	}

	// A new repository password does.
	f.local.RepoPassword = "test-repo-password-rotated"
	if err := f.src.Destinations.Update(ctx, f.local); err != nil {
		t.Fatal(err)
	}
	if st, _ := LoadStatus(ctx, f.src); !st.Stale {
		t.Error("a changed repository password did not make the kit stale")
	}

	// A fresh export clears it; then a new destination makes it stale again.
	f.export(t, now)
	if st, _ := LoadStatus(ctx, f.src); st.Stale {
		t.Error("stale right after an export")
	}
	if err := f.src.Destinations.Create(ctx, &db.Destination{Name: "new", Type: "local", Enabled: true, Config: `{"path":"/srv/new"}`}); err != nil {
		t.Fatal(err)
	}
	if st, _ := LoadStatus(ctx, f.src); !st.Stale {
		t.Error("a new destination did not make the kit stale")
	}

	// So does a new archive key.
	f.export(t, now)
	if _, err := selfbackup.RotateKey(ctx, f.src.Settings, now); err != nil {
		t.Fatal(err)
	}
	if st, _ := LoadStatus(ctx, f.src); !st.Stale {
		t.Error("a new archive key did not make the kit stale")
	}

	// And a different server key.
	f.export(t, now)
	f.src.SecretKey = "test-server-key-rotated"
	if st, _ := LoadStatus(ctx, f.src); !st.Stale {
		t.Error("a different server key did not make the kit stale")
	}
}

// The audit entry and the record are one transaction: when the audit write
// fails, nothing is recorded (and the API withholds the kit).
func TestCommitExport_AuditFailureRecordsNothing(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	_, _, rec, err := Export(ctx, f.src, "admin@example.com", testPassphrase, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if err := f.gdb.Migrator().DropTable(&db.AuditLog{}); err != nil {
		t.Fatal(err)
	}
	if err := f.store.CommitExport(ctx, &db.AuditLog{Action: "recovery_kit.export"}, rec); err == nil {
		t.Fatal("CommitExport succeeded without an audit table")
	}
	if st, err := LoadStatus(ctx, f.src); err != nil || st.Generated {
		t.Fatalf("status after a failed commit = %+v, %v", st, err)
	}
}

// Every archive key is in the kit, oldest first, in a form `age -d -i`
// reads, and each opens what was encrypted to it.
func TestKitCarriesEveryArchiveKey(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	if _, err := selfbackup.SaveSettings(ctx, f.src.Settings, selfbackup.Settings{
		Enabled: true, DestinationID: &f.local.ID, Schedule: "0 3 * * *", KeepLast: 5,
	}, time.Now()); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 3, 4, 5, 6, 7, 0, time.UTC)
	k1, err := selfbackup.EnsureKey(ctx, f.src.Settings, now)
	if err != nil {
		t.Fatal(err)
	}
	k2, err := selfbackup.RotateKey(ctx, f.src.Settings, now.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if len(k2) != 2 || k2[0].Identity.String() != k1[0].Identity.String() {
		t.Fatalf("rotation did not keep the first key: %d keys", len(k2))
	}
	doc, err := Decrypt(f.export(t, now), testPassphrase)
	if err != nil {
		t.Fatal(err)
	}
	ids, err := age.ParseIdentities(bytes.NewReader([]byte(k2.IdentityFile())))
	if err != nil || len(ids) != 2 {
		t.Fatalf("identity file: %d identities, %v", len(ids), err)
	}
	for _, key := range k2 {
		if !bytes.Contains(doc, []byte(key.Identity.String())) {
			t.Errorf("the kit lacks the archive key created %s", key.CreatedAt)
		}
	}
	if !bytes.Contains(doc, []byte("age -d -i arkeep-server-keys.txt")) {
		t.Error("the kit does not say how to decrypt the archive")
	}
}

func TestDescribe_RestURLWithoutCredentials(t *testing.T) {
	for _, tc := range []struct{ config, want string }{
		{`{"url":"https://backup:TEST-REST-PASS-not-real@rest.example.com:8000/repo"}`, "rest:https://rest.example.com:8000/repo"},
		{`{"url":"https://rest.example.com/repo"}`, "rest:https://rest.example.com/repo"},
	} {
		d := describe(&db.Destination{Name: "r", Type: "rest", Config: tc.config}, "p")
		if d.Repository != tc.want {
			t.Errorf("repository = %q, want %q", d.Repository, tc.want)
		}
		hasNote := false
		for _, n := range d.Notes {
			hasNote = hasNote || strings.Contains(n, "user and password")
		}
		if hasNote != strings.Contains(tc.config, "@") {
			t.Errorf("%s: credentials note = %v", tc.config, hasNote)
		}
		if strings.Contains(string(Render(Kit{Destinations: []Destination{d}})), "TEST-REST-PASS-not-real") {
			t.Error("the kit carries the REST password")
		}
	}
}
