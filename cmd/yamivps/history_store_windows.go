package main

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"slices"

	fileops "github.com/Ymakercc/YamiVPS/internal/sftp"
	"github.com/Ymakercc/YamiVPS/internal/storage"
)

type historyPolicy struct {
	File    string
	Days    int
	Streams map[string]string
}

func (p historyPolicy) valid() bool {
	if p.File == "" {
		return p.Days == 0 && len(p.Streams) == 0
	}
	if !idPattern.MatchString(p.File) || !slices.Contains([]int{0, 1, 7, 30}, p.Days) || len(p.Streams) > 200 {
		return false
	}
	seen := map[string]bool{}
	for id, s := range p.Streams {
		if !idPattern.MatchString(id) || !idPattern.MatchString(s) || seen[s] {
			return false
		}
		seen[s] = true
	}
	return true
}

type historyDB struct {
	db     *sql.DB
	cipher cipher.AEAD
	file   string
}

const historyBudget = 256 << 20
const historyPages = 48000
const historyBusy = "历史队列拥塞，部分数据未保存"
const historyBroken = "历史存储异常，已停止读写并保留原库"
const historyTrimmed = "存储接近上限，已淘汰最早的数据"

func historyPath(dir, file string) string {
	return filepath.Join(dataFolder(dir, "History"), "metrics-"+file+".db")
}
func openHistory(ctx context.Context, dir, file string, create bool) (*historyDB, error) {
	if !idPattern.MatchString(file) {
		return nil, invalid
	}
	path := historyPath(dir, file)
	if !storage.PrivateDirectory(filepath.Dir(path)) {
		return nil, storage.ErrPermissions
	}
	if _, e := os.Lstat(path + ".blocked"); !os.IsNotExist(e) {
		return nil, invalid
	}
	for _, suffix := range []string{"", "-journal", "-wal", "-shm"} {
		name := path + suffix
		if !fileops.LocalSafe(name) {
			return nil, fileops.ErrUnsafePath
		}
		f, e := os.Open(name)
		if os.IsNotExist(e) {
			continue
		}
		if e != nil {
			return nil, e
		}
		if !storage.TrustedFile(f) {
			f.Close()
			return nil, fileops.ErrUnsafePath
		}
		n, e := localPart(f)
		f.Close()
		if e != nil || create || n > historyBudget || suffix == "" && n < 512 {
			return nil, fileops.ErrUnsafePath
		}
	}
	if create {
		f, e := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
		if e != nil {
			return nil, e
		}
		if !storage.TrustedFile(f) {
			f.Close()
			return nil, fileops.ErrUnsafePath
		}
		f.Close()
	}
	u := url.URL{Scheme: "file", Path: "/" + filepath.ToSlash(path), RawQuery: "mode=rw"}
	db, e := sql.Open("sqlite", u.String())
	if e != nil {
		return nil, e
	}
	ok := false
	defer func() {
		if !ok {
			db.Close()
		}
	}()
	db.SetMaxOpenConns(1)
	if _, e = db.ExecContext(ctx, "PRAGMA trusted_schema=OFF; PRAGMA temp_store=MEMORY; PRAGMA busy_timeout=500; PRAGMA synchronous=FULL; PRAGMA locking_mode=EXCLUSIVE; PRAGMA journal_mode=DELETE;"); e != nil {
		return nil, e
	}
	var pages, sz int
	if db.QueryRowContext(ctx, "PRAGMA page_size").Scan(&sz) != nil || sz != 4096 || db.QueryRowContext(ctx, fmt.Sprintf("PRAGMA max_page_count=%d", historyPages)).Scan(&pages) != nil || pages > historyPages {
		return nil, invalid
	}
	if create {
		if _, e = db.ExecContext(ctx, `CREATE TABLE vault(wrapped BLOB NOT NULL,proof BLOB NOT NULL);
  CREATE TABLE series(s TEXT,step INTEGER,t INTEGER,body BLOB NOT NULL,PRIMARY KEY(s,step,t)) WITHOUT ROWID;
  CREATE INDEX expires ON series(step,t);`); e != nil {
			return nil, e
		}
	}
	var key, wrapped, proof []byte
	if create {
		key = make([]byte, 32)
		rand.Read(key)
		wrapped, e = storage.Wrap(key, false)
	} else {
		e = db.QueryRowContext(ctx, "SELECT wrapped,proof FROM vault WHERE length(wrapped)<=65536 AND length(proof)<256").Scan(&wrapped, &proof)
		if e == nil {
			key, e = storage.Wrap(wrapped, true)
		}
	}
	defer clear(key)
	if e != nil || len(key) != 32 {
		return nil, invalid
	}
	block, e := aes.NewCipher(key)
	if e != nil {
		return nil, e
	}
	g, e := cipher.NewGCMWithRandomNonce(block)
	if e != nil {
		return nil, e
	}
	aad := []byte("YamiVPS/history/v1/" + file)
	if create {
		_, e = db.ExecContext(ctx, "INSERT INTO vault VALUES(?,?)", wrapped, g.Seal(nil, nil, nil, aad))
	} else {
		_, e = g.Open(nil, nil, proof, aad)
	}
	if e != nil {
		return nil, e
	}
	ok = true
	return &historyDB{db, g, file}, nil
}
func (d *historyDB) aad(s string, step, t int64) []byte {
	return []byte(fmt.Sprintf("YamiVPS/history/v1/%s/%s/%d/%d", d.file, s, step, t))
}
func (d *historyDB) decode(s string, step, t int64, blob []byte) (historyBucket, error) {
	var b historyBucket
	raw, e := d.cipher.Open(nil, nil, blob, d.aad(s, step, t))
	if e != nil {
		return b, e
	}
	defer clear(raw)
	if len(raw) > 1<<20 || json.Unmarshal(raw, &b) != nil || len(b.Spans) == 0 {
		return b, invalid
	}
	return b, nil
}

type historyBatch struct {
	stream string
	bucket historyBucket
	marks  []HistoryMark
}

func (d *historyDB) write(ctx context.Context, q historyBatch) error {
	tx, e := d.db.BeginTx(ctx, nil)
	if e != nil {
		return e
	}
	defer tx.Rollback()
	put := func(step, t int64, v any) error {
		raw, e := json.Marshal(v)
		if e != nil {
			return e
		}
		defer clear(raw)
		if len(raw) > 1<<20 {
			return invalid
		}
		blob := d.cipher.Seal(nil, nil, raw, d.aad(q.stream, step, t))
		_, e = tx.ExecContext(ctx, "INSERT OR REPLACE INTO series VALUES(?,?,?,?)", q.stream, step, t, blob)
		return e
	}
	if len(q.bucket.Spans) == 1 && q.bucket.Spans[0].State != hOnline && q.bucket.Spans[0].State != hDown {
		if e = put(-1, q.bucket.Spans[0].To, q.bucket); e != nil {
			return e
		}
	} else if len(q.bucket.Spans) > 0 {
		for _, step := range historySteps {
			at := q.bucket.Spans[0].From / step * step
			var raw []byte
			var x historyBucket
			e = tx.QueryRowContext(ctx, "SELECT CASE WHEN length(body)<=1048604 THEN body END FROM series WHERE s=? AND step=? AND t=?", q.stream, step, at).Scan(&raw)
			if e == nil {
				x, e = d.decode(q.stream, step, at, raw)
				if e != nil {
					return e
				}
			} else if !errors.Is(e, sql.ErrNoRows) {
				return e
			}
			if !x.merge(q.bucket) {
				return errors.New("history timestamp overlap")
			}
			if e = put(step, at, x); e != nil {
				return e
			}
		}
	}
	// Each occurrence occupies one authenticated row, even for simultaneous alarms.
	for _, m := range q.marks {
		base := m.At * 64
		var slot int64
		if e = tx.QueryRowContext(ctx, "SELECT coalesce(max(t)+1,?) FROM series WHERE s=? AND step=0 AND t>=? AND t<?", base, q.stream, base, base+64).Scan(&slot); e != nil {
			return e
		}
		if slot < base+64 {
			if e = put(0, slot, []HistoryMark{m}); e != nil {
				return e
			}
		}
	}
	if len(q.marks) > 0 {
		if _, e = tx.ExecContext(ctx, "DELETE FROM series WHERE (s,step,t) IN (SELECT s,step,t FROM series WHERE step=0 ORDER BY t DESC LIMIT -1 OFFSET 5000)"); e != nil {
			return e
		}
	}
	if ctx.Err() != nil {
		return stale
	}
	return tx.Commit()
}
func (d *historyDB) readMarks(s string, at int64, raw []byte, out *[]HistoryMark) error {
	plain, e := d.cipher.Open(nil, nil, raw, d.aad(s, 0, at))
	if e != nil {
		return e
	}
	defer clear(plain)
	return json.Unmarshal(plain, out)
}
func (d *historyDB) prune(ctx context.Context, p historyPolicy, now int64) (bool, error) {
	return d.pruneTo(ctx, p, now, historyPages-1024)
}
func (d *historyDB) pruneTo(ctx context.Context, p historyPolicy, now int64, limit int) (bool, error) {
	// Bounded transactions leave space for the rollback journal, including on restart.
	remove := func(filter string, args ...any) error {
		for {
			res, e := d.db.ExecContext(ctx, "DELETE FROM series WHERE (s,step,t) IN (SELECT s,step,t FROM series WHERE "+filter+" LIMIT 512)", args...)
			if e != nil {
				return e
			}
			n, e := res.RowsAffected()
			if e != nil || n < 512 {
				return e
			}
		}
	}
	ids := map[string]bool{}
	for _, s := range p.Streams {
		ids[s] = true
	}
	rows, e := d.db.QueryContext(ctx, "SELECT DISTINCT s FROM series")
	if e != nil {
		return false, e
	}
	var obsolete []string
	for rows.Next() {
		var id string
		if e = rows.Scan(&id); e != nil {
			rows.Close()
			return false, e
		}
		if !ids[id] || p.Days == 0 {
			obsolete = append(obsolete, id)
		}
	}
	rows.Close()
	if e = rows.Err(); e != nil {
		return false, e
	}
	for _, id := range obsolete {
		if e = remove("s=?", id); e != nil {
			return false, e
		}
	}
	for i, step := range historySteps {
		span := min([]int64{dayMS, 7 * dayMS, 30 * dayMS}[i], int64(p.Days)*dayMS)
		if e = remove("step=? AND t<=?", step, now/step*step-span); e != nil {
			return false, e
		}
	}
	if e = remove("step=0 AND t<?", (now-int64(p.Days)*dayMS)*64); e != nil {
		return false, e
	}
	if e = remove("step=-1 AND t<?", now-int64(p.Days)*dayMS); e != nil {
		return false, e
	}
	if _, e = d.db.ExecContext(ctx, "DELETE FROM series WHERE (s,step,t) IN (SELECT s,step,t FROM series WHERE step=0 ORDER BY t DESC LIMIT -1 OFFSET 5000)"); e != nil {
		return false, e
	}
	trimmed := false
	for {
		var pages, free int
		if d.db.QueryRowContext(ctx, "PRAGMA page_count").Scan(&pages) != nil || d.db.QueryRowContext(ctx, "PRAGMA freelist_count").Scan(&free) != nil {
			return false, invalid
		}
		if pages-free < limit {
			return trimmed, nil
		}
		res, e := d.db.ExecContext(ctx, "DELETE FROM series WHERE (s,step,t) IN (SELECT s,step,t FROM series ORDER BY CASE WHEN step=0 THEN t/64 ELSE t END LIMIT 512)")
		if e != nil {
			return false, e
		}
		n, e := res.RowsAffected()
		if e != nil || n == 0 {
			return false, invalid
		}
		trimmed = true
	}
}

type historyRead struct {
	stream                string
	step, start, end, now int64
	reply                 chan historyResult
}
type historyResult struct {
	data, trend []historyBucket
	marks       []HistoryMark
}

func (d *historyDB) load(ctx context.Context, r historyRead) (historyResult, error) {
	var result historyResult
	fetch := func(step, start, end int64, dest *[]historyBucket) error {
		rows, e := d.db.QueryContext(ctx, "SELECT t,CASE WHEN length(body)<=1048604 THEN body END FROM series WHERE s=? AND step=? AND t>=? AND t<? ORDER BY t", r.stream, step, start, end)
		if e != nil {
			return e
		}
		defer rows.Close()
		for rows.Next() {
			var at int64
			var raw []byte
			if e = rows.Scan(&at, &raw); e != nil {
				return e
			}
			if step == 0 {
				var m []HistoryMark
				if e = d.readMarks(r.stream, at, raw, &m); e != nil {
					return e
				}
				result.marks = append(result.marks, m...)
			} else {
				v, e := d.decode(r.stream, step, at, raw)
				if e != nil {
					return e
				}
				*dest = append(*dest, v)
			}
		}
		return rows.Err()
	}
	if e := fetch(r.step, r.start/r.step*r.step, r.end, &result.data); e != nil {
		return result, e
	}
	if e := fetch(-1, r.start, r.now+1, &result.data); e != nil {
		return result, e
	}
	if e := fetch(hourMS, r.now-7*dayMS, r.now, &result.trend); e != nil {
		return result, e
	}
	e := fetch(0, r.start*64, r.end*64, nil)
	return result, e
}
