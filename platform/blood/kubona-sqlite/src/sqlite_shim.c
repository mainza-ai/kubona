#include <errno.h>
#include <fcntl.h>
#include <sqlite3.h>
#include <stdint.h>
#include <stdlib.h>
#include <string.h>
#include <sys/file.h>
#include <unistd.h>

typedef struct {
    sqlite3 *db;
} kubona_sql_handle;

int32_t kubona_flock_acquire(const uint8_t *path, size_t path_len) {
    char *cpath = (char *)malloc(path_len + 1);
    if (!cpath) return -1;
    memcpy(cpath, path, path_len);
    cpath[path_len] = '\0';
    int fd = open(cpath, O_CREAT | O_RDWR, 0600);
    free(cpath);
    if (fd < 0) return -1;
    if (flock(fd, LOCK_EX | LOCK_NB) != 0) {
        int e = errno;
        close(fd);
        return (e == EWOULDBLOCK || e == EAGAIN) ? -2 : -1;
    }
    return fd;
}

int32_t kubona_flock_release(int32_t fd) {
    if (fd < 0) return 0;
    (void)flock(fd, LOCK_UN);
    return close(fd);
}

int64_t kubona_sql_open(const uint8_t *path, size_t path_len) {
    char *cpath = (char *)malloc(path_len + 1);
    if (!cpath) return 0;
    memcpy(cpath, path, path_len);
    cpath[path_len] = '\0';
    sqlite3 *db = NULL;
    int rc = sqlite3_open_v2(
        cpath,
        &db,
        SQLITE_OPEN_READWRITE | SQLITE_OPEN_CREATE | SQLITE_OPEN_FULLMUTEX,
        NULL
    );
    free(cpath);
    if (rc != SQLITE_OK) {
        if (db) sqlite3_close(db);
        return 0;
    }
    sqlite3_busy_timeout(db, 5000);
    kubona_sql_handle *h = (kubona_sql_handle *)malloc(sizeof(*h));
    if (!h) {
        sqlite3_close(db);
        return 0;
    }
    h->db = db;
    return (int64_t)(uintptr_t)h;
}

int32_t kubona_sql_close(int64_t handle) {
    if (handle == 0) return 0;
    kubona_sql_handle *h = (kubona_sql_handle *)(uintptr_t)handle;
    int rc = sqlite3_close_v2(h->db);
    free(h);
    return rc;
}

int32_t kubona_sql_exec(int64_t handle, const uint8_t *sql, size_t sql_len) {
    if (handle == 0) return SQLITE_MISUSE;
    kubona_sql_handle *h = (kubona_sql_handle *)(uintptr_t)handle;
    char *csql = (char *)malloc(sql_len + 1);
    if (!csql) return SQLITE_NOMEM;
    memcpy(csql, sql, sql_len);
    csql[sql_len] = '\0';
    int rc = sqlite3_exec(h->db, csql, NULL, NULL, NULL);
    free(csql);
    return rc;
}

int32_t kubona_sql_query_text(int64_t handle, const uint8_t *sql, size_t sql_len,
                              uint8_t *out_buf, size_t out_cap, size_t *out_len) {
    if (handle == 0 || !out_len) return SQLITE_MISUSE;
    *out_len = 0;
    kubona_sql_handle *h = (kubona_sql_handle *)(uintptr_t)handle;
    sqlite3_stmt *stmt = NULL;
    int rc = sqlite3_prepare_v2(h->db, (const char *)sql, (int)sql_len, &stmt, NULL);
    if (rc != SQLITE_OK) return rc;
    rc = sqlite3_step(stmt);
    if (rc == SQLITE_ROW) {
        const unsigned char *txt = sqlite3_column_text(stmt, 0);
        int n = sqlite3_column_bytes(stmt, 0);
        if (txt && n > 0) {
            size_t copy = (size_t)n < out_cap ? (size_t)n : out_cap;
            if (copy > 0 && out_buf) memcpy(out_buf, txt, copy);
            *out_len = (size_t)n;
        }
        rc = SQLITE_OK;
    } else if (rc == SQLITE_DONE) {
        rc = SQLITE_OK;
    }
    sqlite3_finalize(stmt);
    return rc;
}
