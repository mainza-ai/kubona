# Production OpenBao profile configuration (profile: openbao).
# Loopback-only published port is enforced by compose; inside the compose
# network the listener has TLS disabled. For a non-loopback host, mount a TLS
# config/cert override (tls_disable=false) or front with WireGuard/SSH tunnel.
# OpenBao 2.7 removed the file backend; PebbleDB is the embedded single-node
# replacement. The bao-data volume is mounted at /openbao/file (an image-owned
# directory so Docker preserves openbao:openbao ownership on first creation).
storage "pebbledb" {
  path = "/openbao/file"
}

listener "tcp" {
  address     = "0.0.0.0:8200"
  tls_disable = true
}

disable_mlock = true
api_addr      = "http://127.0.0.1:8200"
ui            = false
