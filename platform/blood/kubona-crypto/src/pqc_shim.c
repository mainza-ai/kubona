#include <stddef.h>
#include <stdint.h>
#include <string.h>
#include <sys/stat.h>

#include <openssl/aead.h>
#include <openssl/bio.h>
#include <openssl/bytestring.h>
#include <openssl/curve25519.h>
#include <openssl/digest.h>
#include <openssl/err.h>
#include <openssl/evp.h>
#include <openssl/hkdf.h>
#include <openssl/mem.h>
#include <openssl/nid.h>
#include <openssl/ssl.h>
#include <openssl/x509.h>

/* 100% PUBLIC OPENSSL_EXPORT AWS-LC APIs ONLY (zero internal symbols). */

int32_t kubona_pqc_x25519(const uint8_t *priv32, size_t priv_len,
                          const uint8_t *peer32, size_t peer_len,
                          uint8_t *shared_out, size_t shared_len,
                          uint8_t *pub_out, size_t pub_len) {
    ERR_clear_error();
    if (priv_len != 32 || peer_len != 32 || shared_len != 32 || pub_len != 32) return -1;
    X25519_public_from_private(pub_out, priv32);
    if (X25519(shared_out, priv32, peer32) != 1) return -2;
    return 0;
}

int32_t kubona_pqc_hkdf_sha384(const uint8_t *secret, size_t secret_len,
                               const uint8_t *salt, size_t salt_len,
                               const uint8_t *info, size_t info_len,
                               uint8_t *out, size_t out_len) {
    ERR_clear_error();
    if (HKDF(out, out_len, EVP_sha384(), secret, secret_len, salt, salt_len, info, info_len) != 1) {
        return -1;
    }
    return 0;
}

int32_t kubona_pqc_aes256_gcm_seal(const uint8_t *key, size_t key_len,
                                   const uint8_t *nonce, size_t nonce_len,
                                   const uint8_t *aad, size_t aad_len,
                                   const uint8_t *pt, size_t pt_len,
                                   uint8_t *ct_out, size_t ct_cap,
                                   size_t *ct_len_out) {
    ERR_clear_error();
    if (key_len != 32 || nonce_len != 12 || !ct_len_out) return -1;
    EVP_AEAD_CTX ctx;
    if (!EVP_AEAD_CTX_init(&ctx, EVP_aead_aes_256_gcm(), key, key_len, EVP_AEAD_DEFAULT_TAG_LENGTH, NULL)) {
        return -2;
    }
    size_t out_len = 0;
    int ok = EVP_AEAD_CTX_seal(&ctx, ct_out, &out_len, ct_cap, nonce, nonce_len, pt, pt_len, aad, aad_len);
    EVP_AEAD_CTX_cleanup(&ctx);
    if (!ok) return -3;
    *ct_len_out = out_len;
    return 0;
}

int32_t kubona_pqc_aes256_gcm_open(const uint8_t *key, size_t key_len,
                                   const uint8_t *nonce, size_t nonce_len,
                                   const uint8_t *aad, size_t aad_len,
                                   const uint8_t *ct, size_t ct_len,
                                   uint8_t *pt_out, size_t pt_cap,
                                   size_t *pt_len_out) {
    ERR_clear_error();
    if (key_len != 32 || nonce_len != 12 || !pt_len_out) return -1;
    EVP_AEAD_CTX ctx;
    if (!EVP_AEAD_CTX_init(&ctx, EVP_aead_aes_256_gcm(), key, key_len, EVP_AEAD_DEFAULT_TAG_LENGTH, NULL)) {
        return -2;
    }
    size_t out_len = 0;
    int ok = EVP_AEAD_CTX_open(&ctx, pt_out, &out_len, pt_cap, nonce, nonce_len, ct, ct_len, aad, aad_len);
    EVP_AEAD_CTX_cleanup(&ctx);
    if (!ok) return -3;
    *pt_len_out = out_len;
    return 0;
}

int32_t kubona_pqc_mlkem768_decaps_from_seed(const uint8_t *seed64, size_t seed_len,
                                             const uint8_t *ct, size_t ct_len,
                                             uint8_t *pk_out, size_t pk_cap,
                                             uint8_t *ss_out, size_t ss_cap) {
    ERR_clear_error();
    if (seed_len != 64 || ct_len != 1088 || pk_cap < 1184 || ss_cap < 32) return -1;
    /* RFC 9935 PrivateKeyInfo DER wrapping 64-byte ML-KEM-768 seed (OID 2.16.840.1.101.3.4.4.2) */
    static const uint8_t pkcs8_prefix[22] = {
        0x30, 0x54,
        0x02, 0x01, 0x00,
        0x30, 0x0b, 0x06, 0x09, 0x60, 0x86, 0x48, 0x01, 0x65, 0x03, 0x04, 0x04, 0x02,
        0x04, 0x42, 0x80, 0x40
    };
    uint8_t der[86];
    memcpy(der, pkcs8_prefix, sizeof(pkcs8_prefix));
    memcpy(der + sizeof(pkcs8_prefix), seed64, 64);
    CBS cbs;
    CBS_init(&cbs, der, sizeof(der));
    EVP_PKEY *pkey = EVP_parse_private_key(&cbs);
    OPENSSL_cleanse(der, sizeof(der));
    if (!pkey) return -2;
    size_t pk_len = pk_cap;
    if (EVP_PKEY_get_raw_public_key(pkey, pk_out, &pk_len) != 1 || pk_len != 1184) {
        EVP_PKEY_free(pkey);
        return -5;
    }
    EVP_PKEY_CTX *ctx = EVP_PKEY_CTX_new(pkey, NULL);
    if (!ctx) {
        EVP_PKEY_free(pkey);
        return -3;
    }
    size_t ss_len = ss_cap;
    int ok = EVP_PKEY_decapsulate(ctx, ss_out, &ss_len, ct, ct_len);
    EVP_PKEY_CTX_free(ctx);
    EVP_PKEY_free(pkey);
    if (ok != 1 || ss_len != 32) return -4;
    return 0;
}

int32_t kubona_pqc_mldsa65_sign(const uint8_t *seed32, size_t seed_len,
                                const uint8_t *msg, size_t msg_len,
                                uint8_t *pk_out, size_t pk_cap,
                                uint8_t *sig_out, size_t sig_cap) {
    ERR_clear_error();
    if (seed_len != 32 || pk_cap < 1952 || sig_cap < 3309) return -1;
    EVP_PKEY *pkey = EVP_PKEY_pqdsa_new_raw_private_key(NID_MLDSA65, seed32, seed_len);
    if (!pkey) return -2;
    size_t pk_len = pk_cap;
    if (EVP_PKEY_get_raw_public_key(pkey, pk_out, &pk_len) != 1 || pk_len != 1952) {
        EVP_PKEY_free(pkey);
        return -3;
    }
    EVP_MD_CTX *mctx = EVP_MD_CTX_new();
    if (!mctx) {
        EVP_PKEY_free(pkey);
        return -4;
    }
    size_t siglen = sig_cap;
    int ok = EVP_DigestSignInit(mctx, NULL, NULL, NULL, pkey) == 1 &&
             EVP_DigestSign(mctx, sig_out, &siglen, msg, msg_len) == 1;
    EVP_MD_CTX_free(mctx);
    EVP_PKEY_free(pkey);
    if (!ok || siglen != 3309) return -5;
    return 0;
}

int32_t kubona_pqc_mldsa65_verify(const uint8_t *pk, size_t pk_len,
                                  const uint8_t *msg, size_t msg_len,
                                  const uint8_t *sig, size_t sig_len) {
    ERR_clear_error();
    if (pk_len != 1952 || sig_len != 3309) return -1;
    EVP_PKEY *pkey = EVP_PKEY_pqdsa_new_raw_public_key(NID_MLDSA65, pk, pk_len);
    if (!pkey) return -2;
    EVP_MD_CTX *mctx = EVP_MD_CTX_new();
    if (!mctx) {
        EVP_PKEY_free(pkey);
        return -3;
    }
    int ok = EVP_DigestVerifyInit(mctx, NULL, NULL, NULL, pkey) == 1 &&
             EVP_DigestVerify(mctx, sig, sig_len, msg, msg_len) == 1;
    EVP_MD_CTX_free(mctx);
    EVP_PKEY_free(pkey);
    return ok ? 0 : -4;
}

static EVP_PKEY *make_ec_p256_key(void) {
    EVP_PKEY_CTX *kctx = EVP_PKEY_CTX_new_id(EVP_PKEY_EC, NULL);
    if (!kctx) return NULL;
    EVP_PKEY *pkey = NULL;
    if (EVP_PKEY_keygen_init(kctx) != 1 ||
        EVP_PKEY_CTX_set_ec_paramgen_curve_nid(kctx, NID_X9_62_prime256v1) != 1 ||
        EVP_PKEY_keygen(kctx, &pkey) != 1) {
        EVP_PKEY_CTX_free(kctx);
        return NULL;
    }
    EVP_PKEY_CTX_free(kctx);
    return pkey;
}

static X509 *make_self_signed_cert(EVP_PKEY *pkey) {
    X509 *cert = X509_new();
    if (!cert) return NULL;
    X509_set_version(cert, 2);
    ASN1_INTEGER_set(X509_get_serialNumber(cert), 1);
    X509_gmtime_adj(X509_getm_notBefore(cert), -60);
    X509_gmtime_adj(X509_getm_notAfter(cert), 3600);
    X509_set_pubkey(cert, pkey);
    X509_NAME *name = X509_get_subject_name(cert);
    X509_NAME_add_entry_by_txt(name, "CN", MBSTRING_ASC, (const unsigned char *)"kubona.local", -1, -1, 0);
    X509_set_issuer_name(cert, name);
    if (!X509_sign(cert, pkey, EVP_sha256())) {
        X509_free(cert);
        return NULL;
    }
    return cert;
}

int32_t kubona_pqc_tls13_hybrid_self_test(void) {
    ERR_clear_error();
    EVP_PKEY *skey = make_ec_p256_key();
    if (!skey) return -1;
    X509 *scert = make_self_signed_cert(skey);
    if (!scert) {
        EVP_PKEY_free(skey);
        return -2;
    }
    SSL_CTX *sctx = SSL_CTX_new(TLS_server_method());
    SSL_CTX *cctx = SSL_CTX_new(TLS_client_method());
    if (!sctx || !cctx) {
        if (sctx) SSL_CTX_free(sctx);
        if (cctx) SSL_CTX_free(cctx);
        X509_free(scert);
        EVP_PKEY_free(skey);
        return -3;
    }

    uint16_t groups[1] = { SSL_GROUP_X25519_MLKEM768 };
    SSL_CTX_set_min_proto_version(sctx, TLS1_3_VERSION);
    SSL_CTX_set_max_proto_version(sctx, TLS1_3_VERSION);
    SSL_CTX_set_min_proto_version(cctx, TLS1_3_VERSION);
    SSL_CTX_set_max_proto_version(cctx, TLS1_3_VERSION);
    if (SSL_CTX_set1_group_ids(sctx, groups, 1) != 1 ||
        SSL_CTX_set1_group_ids(cctx, groups, 1) != 1 ||
        SSL_CTX_use_certificate(sctx, scert) != 1 ||
        SSL_CTX_use_PrivateKey(sctx, skey) != 1) {
        SSL_CTX_free(cctx);
        SSL_CTX_free(sctx);
        X509_free(scert);
        EVP_PKEY_free(skey);
        return -4;
    }
    SSL_CTX_set_verify(cctx, SSL_VERIFY_NONE, NULL);

    SSL *srv = SSL_new(sctx);
    SSL *cli = SSL_new(cctx);
    BIO *cli_bio = NULL, *srv_bio = NULL;
    if (BIO_new_bio_pair(&cli_bio, 65536, &srv_bio, 65536) != 1) {
        SSL_free(cli);
        SSL_free(srv);
        SSL_CTX_free(cctx);
        SSL_CTX_free(sctx);
        X509_free(scert);
        EVP_PKEY_free(skey);
        return -7;
    }
    SSL_set_bio(cli, cli_bio, cli_bio);
    SSL_set_bio(srv, srv_bio, srv_bio);
    SSL_set_connect_state(cli);
    SSL_set_accept_state(srv);

    int c_done = 0, s_done = 0;
    for (int i = 0; i < 32 && !(c_done && s_done); i++) {
        if (!c_done) {
            int r = SSL_do_handshake(cli);
            if (r == 1) c_done = 1;
            else {
                int err = SSL_get_error(cli, r);
                if (err != SSL_ERROR_WANT_READ && err != SSL_ERROR_WANT_WRITE) break;
            }
        }
        if (!s_done) {
            int r = SSL_do_handshake(srv);
            if (r == 1) s_done = 1;
            else {
                int err = SSL_get_error(srv, r);
                if (err != SSL_ERROR_WANT_READ && err != SSL_ERROR_WANT_WRITE) break;
            }
        }
    }
    int32_t ret = -12;
    if (c_done && s_done) {
        uint16_t cg = SSL_get_group_id(cli);
        uint16_t sg = SSL_get_group_id(srv);
        ret = (cg == SSL_GROUP_X25519_MLKEM768 && sg == SSL_GROUP_X25519_MLKEM768) ? (int32_t)cg : -13;
    }
    SSL_free(cli);
    SSL_free(srv);
    SSL_CTX_free(cctx);
    SSL_CTX_free(sctx);
    X509_free(scert);
    EVP_PKEY_free(skey);
    return ret;
}

int32_t kubona_pqc_chmod_0600(const uint8_t *path, size_t path_len) {
    if (!path || path_len == 0 || path_len >= 4096) return -1;
    char buf[4096];
    memcpy(buf, path, path_len);
    buf[path_len] = '\0';
    return chmod(buf, 0600) == 0 ? 0 : -2;
}

int32_t kubona_pqc_ed25519_sign(const uint8_t *seed32, size_t seed_len,
                                const uint8_t *msg, size_t msg_len,
                                uint8_t *pk_out, size_t pk_cap,
                                uint8_t *sig_out, size_t sig_cap) {
    ERR_clear_error();
    if (seed_len != 32 || pk_cap < 32 || sig_cap < 64) return -1;
    EVP_PKEY *pkey = EVP_PKEY_new_raw_private_key(EVP_PKEY_ED25519, NULL, seed32, 32);
    if (!pkey) return -2;
    size_t pk_len = pk_cap;
    if (EVP_PKEY_get_raw_public_key(pkey, pk_out, &pk_len) != 1 || pk_len != 32) {
        EVP_PKEY_free(pkey);
        return -3;
    }
    EVP_MD_CTX *mctx = EVP_MD_CTX_new();
    if (!mctx) { EVP_PKEY_free(pkey); return -4; }
    size_t sig_len = sig_cap;
    int ok = EVP_DigestSignInit(mctx, NULL, NULL, NULL, pkey) == 1
          && EVP_DigestSign(mctx, sig_out, &sig_len, msg, msg_len) == 1
          && sig_len == 64;
    EVP_MD_CTX_free(mctx);
    EVP_PKEY_free(pkey);
    return ok ? 0 : -5;
}

int32_t kubona_pqc_ed25519_verify(const uint8_t *pk32, size_t pk_len,
                                  const uint8_t *msg, size_t msg_len,
                                  const uint8_t *sig64, size_t sig_len) {
    ERR_clear_error();
    if (pk_len != 32 || sig_len != 64) return -1;
    EVP_PKEY *pkey = EVP_PKEY_new_raw_public_key(EVP_PKEY_ED25519, NULL, pk32, 32);
    if (!pkey) return -2;
    EVP_MD_CTX *mctx = EVP_MD_CTX_new();
    if (!mctx) { EVP_PKEY_free(pkey); return -3; }
    int ok = EVP_DigestVerifyInit(mctx, NULL, NULL, NULL, pkey) == 1
          && EVP_DigestVerify(mctx, sig64, 64, msg, msg_len) == 1;
    EVP_MD_CTX_free(mctx);
    EVP_PKEY_free(pkey);
    return ok ? 0 : -4;
}
