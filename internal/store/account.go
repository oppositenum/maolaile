package store

import (
	"context"
	"crypto/cipher"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"github.com/go-sql-driver/mysql"
)

// Account is one game login stored in the existing tokens table.
type Account struct {
	ID          string
	Name        string
	Token       string
	ServerURL   string
	ZoneToken   string
	FamilyID    string
	PullRows    string
	ProxyAddr   string
	DrawStatus  int
	FollowUIDs  string
	Password    string
	HitBossNums int
	InitAnimals string
	AllAnimals  string
}

type AccountStore struct {
	owner string
	db    *sql.DB
	aead  cipher.AEAD
}

func NewAccountStore(db *sql.DB) *AccountStore {
	return &AccountStore{db: db}
}

func Open(dsn string) (*sql.DB, error) {
	db, err := sql.Open("mysql", dsn)
	if err != nil {
		return nil, fmt.Errorf("open mysql: %w", err)
	}
	if err := db.Ping(); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("ping mysql: %w", err)
	}
	return db, nil
}

func (s *AccountStore) List(ctx context.Context) ([]Account, error) {
	if !validAccountID(s.owner) {
		return nil, ErrOwnership
	}
	rows, err := s.db.QueryContext(ctx, accountSelect+`
		where owner_id=? and ifnull(state,1) = 1
		order by id`, s.owner)
	if err != nil {
		return nil, fmt.Errorf("list accounts: %w", err)
	}
	defer rows.Close()

	var out []Account
	for rows.Next() {
		account, err := s.scanAccount(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, account)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list accounts: %w", err)
	}
	return out, nil
}

func (s *AccountStore) Get(ctx context.Context, id string) (Account, error) {
	if !validAccountID(s.owner) || !validAccountID(id) {
		return Account{}, ErrOwnership
	}
	row := s.db.QueryRowContext(ctx, accountSelect+`
		where id = ? and owner_id=? and ifnull(state,1) = 1`, id, s.owner)
	account, err := s.scanAccount(row)
	if errors.Is(err, sql.ErrNoRows) {
		return Account{}, ErrNotFound
	}
	if err != nil {
		return Account{}, fmt.Errorf("get account %s: %w", id, err)
	}
	return account, nil
}

type scanner interface {
	Scan(dest ...any) error
}

func (s *AccountStore) scanAccount(row scanner) (Account, error) {
	var account Account
	err := row.Scan(
		&account.ID,
		&account.Name,
		&account.Token,
		&account.ServerURL,
		&account.ZoneToken,
		&account.FamilyID,
		&account.PullRows,
		&account.ProxyAddr,
		&account.DrawStatus,
		&account.FollowUIDs,
		&account.Password,
		&account.HitBossNums, &account.InitAnimals, &account.AllAnimals,
	)
	if err != nil {
		return Account{}, err
	}
	if err = s.unseal(&account); err != nil {
		return Account{}, err
	}
	return account, nil
}

const accountSelect = `
	select id, ifnull(name,''), ifnull(token,''), ifnull(serverURL,''), ifnull(zoneToken,''),
	       ifnull(familyId,''), ifnull(pull_rows,''), ifnull(proxy_addr,''),
	       ifnull(draw_status,0), ifnull(follow_uids,''), ifnull(password,''), ifnull(hit_boss_nums,5),ifnull(init_animals,''),ifnull(all_animals,'')
	from tokens`

// SaveSession writes the login result for one account and returns the stored row.
func (s *AccountStore) SaveSession(ctx context.Context, id, name, token, serverURL, zoneToken, familyID, password string) (Account, error) {
	if !validAccountID(s.owner) || !validAccountID(id) {
		return Account{}, ErrOwnership
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return Account{}, err
	}
	defer tx.Rollback()

	// Lock an existing account before writing. For a missing account the global
	// primary key arbitrates concurrent inserts. Never update a duplicate here.
	var existingOwner string
	err = tx.QueryRowContext(ctx, "SELECT owner_id FROM tokens WHERE id=? FOR UPDATE", id).Scan(&existingOwner)
	missing := errors.Is(err, sql.ErrNoRows)
	if !missing {
		if err != nil {
			return Account{}, err
		}
		if existingOwner != "0" && existingOwner != s.owner {
			return Account{}, ErrOwnership
		}
	}
	// Only a verified login can bind a legacy row. The owner is assigned under
	// the same row lock and rolled back if saving the new session fails.
	if existingOwner == "0" {
		if _, err = tx.ExecContext(ctx, "UPDATE tokens SET owner_id=? WHERE id=? AND owner_id=0", s.owner, id); err != nil {
			return Account{}, err
		}
	}
	query := "UPDATE tokens SET name=?, token=?, serverURL=?, zoneToken=?, password=?, familyId=? WHERE id=? AND owner_id=?"
	if missing {
		query = "INSERT INTO tokens(name,token,serverURL,zoneToken,password,familyId,id,owner_id) VALUES (?,?,?,?,?,?,?,?)"
	}
	_, err = tx.ExecContext(ctx, query, name, s.seal(id, "token", token), serverURL, s.seal(id, "zoneToken", zoneToken), s.seal(id, "password", password), familyID, id, s.owner)
	if err != nil {
		var dbErr *mysql.MySQLError
		if errors.As(err, &dbErr) && dbErr.Number == 1062 {
			return Account{}, ErrOwnership
		}
		return Account{}, fmt.Errorf("save session %s: %w", id, err)
	}
	account, err := s.scanAccount(tx.QueryRowContext(ctx, accountSelect+" WHERE id=? AND owner_id=? AND IFNULL(state,1)=1", id, s.owner))
	if errors.Is(err, sql.ErrNoRows) {
		return Account{}, ErrNotFound
	}
	if err != nil {
		return Account{}, err
	}
	if err = tx.Commit(); err != nil {
		return Account{}, err
	}
	return account, nil
}

// SetPullRows updates one account's animal pull rule and returns the stored row.
func (s *AccountStore) SetPullRows(ctx context.Context, id, rows string) (Account, error) {
	if !validAccountID(s.owner) || !validAccountID(id) {
		return Account{}, ErrOwnership
	}
	_, err := s.db.ExecContext(ctx, `update tokens set pull_rows = ? where id = ? AND owner_id=?`, rows, id, s.owner)
	if err != nil {
		return Account{}, fmt.Errorf("set pull rows %s: %w", id, err)
	}
	return s.Get(ctx, id)
}

// Delete removes one account unless its id is listed in config.cannotdeleteusers.
func (s *AccountStore) Delete(ctx context.Context, id string) error {
	if !validAccountID(s.owner) || !validAccountID(id) {
		return ErrOwnership
	}
	if id == s.owner {
		return ErrProtected
	}
	for _, scope := range []string{"0", s.owner} {
		var protected string
		err := s.db.QueryRowContext(ctx, "SELECT IFNULL(conf_value,'') FROM config WHERE owner_id=? AND conf_key='cannotdeleteusers'", scope).Scan(&protected)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("read protected accounts: %w", err)
		}
		if containsID(protected, id) {
			return ErrProtected
		}
	}
	res, err := s.db.ExecContext(ctx, `delete from tokens where id = ? AND owner_id=? AND id<>owner_id`, id, s.owner)
	if err != nil {
		return fmt.Errorf("delete account %s: %w", id, err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("delete account %s: %w", id, err)
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

func containsID(list, id string) bool {
	for _, part := range strings.Split(list, ",") {
		if strings.TrimSpace(part) == id && id != "" && id != "0" {
			return true
		}
	}
	return false
}

var ErrNotFound = errors.New("account not found")
var ErrProtected = errors.New("系统账号不能删除")

// ResetAnimals starts a new daily baseline for one active account.
func (s *AccountStore) ResetAnimals(ctx context.Context, id, inventory string) error {
	if !validAccountID(s.owner) || !validAccountID(id) {
		return ErrOwnership
	}
	_, err := s.db.ExecContext(ctx, "UPDATE tokens SET init_animals=?, all_animals='{}' WHERE id=? AND owner_id=? AND IFNULL(state,1)=1", inventory, id, s.owner)
	return err
}

func (s *AccountStore) SaveBoard(ctx context.Context, id, board string) error {
	if !validAccountID(s.owner) || !validAccountID(id) {
		return ErrOwnership
	}
	_, err := s.db.ExecContext(ctx, "UPDATE tokens SET all_animals=? WHERE id=? AND owner_id=? AND IFNULL(state,1)=1", board, id, s.owner)
	return err
}

func (s *AccountStore) UpdateZone(ctx context.Context, a Account) error {
	if !validAccountID(s.owner) || !validAccountID(a.ID) {
		return ErrOwnership
	}
	_, err := s.db.ExecContext(ctx, "UPDATE tokens SET serverURL=?,zoneToken=?,name=?,familyId=? WHERE id=? AND owner_id=? AND IFNULL(state,1)=1", a.ServerURL, s.seal(a.ID, "zoneToken", a.ZoneToken), a.Name, a.FamilyID, a.ID, s.owner)
	return err
}
