package crypto

import (
	"crypto/ecdh"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"time"
)

// StreamMagic prefixes the chunked stream envelope v2 used for large files
// (backups, bundles) so encryption/decryption stays memory-bounded.
var StreamMagic = []byte("KUBONAENV2\n")

const (
	StreamEnvelopeType = "kubona.envelope.stream"
	DefaultStreamChunk = 4 << 20 // 4 MiB plaintext chunks
	maxStreamHeader    = 4 << 20
)

// StreamHeader is the authenticated JSON header of a stream envelope.
type StreamHeader struct {
	V                 int                 `json:"v"`
	Type              string              `json:"type"`
	Suite             string              `json:"suite"`
	KEM               string              `json:"kem"`
	KDF               string              `json:"kdf"`
	AEAD              string              `json:"aead"`
	ID                string              `json:"id"`
	Kid               string              `json:"kid"`
	Recipients        []EnvelopeRecipient `json:"recipients"`
	EphemeralX25519PK string              `json:"ephemeral_x25519_pk"`
	NoncePrefix       string              `json:"nonce_prefix"`
	ChunkSize         int                 `json:"chunk_size"`
	PlaintextSize     int64               `json:"plaintext_size"`
	AAD               map[string]string   `json:"aad"`
	CreatedAt         string              `json:"created_at"`
}

func streamWrapAAD(envID, kid string) []byte {
	return []byte("kubona-envelope-stream-wrap-v2|" + envID + "|" + kid)
}

func streamChunkAAD(headerBytes []byte, counter uint32) []byte {
	aad := make([]byte, 0, len("kubona-stream-chunk-v2|")+len(headerBytes)+4)
	aad = append(aad, []byte("kubona-stream-chunk-v2|")...)
	aad = append(aad, headerBytes...)
	var c [4]byte
	binary.BigEndian.PutUint32(c[:], counter)
	aad = append(aad, c[:]...)
	return aad
}

func streamNonce(prefix []byte, counter uint32) []byte {
	n := make([]byte, 12)
	copy(n, prefix)
	binary.BigEndian.PutUint32(n[8:], counter)
	return n
}

// SealEnvelopeStream encrypts plainSize bytes from in to out as a chunked
// hybrid envelope. It never buffers the whole payload in memory.
func SealEnvelopeStream(in io.Reader, plainSize int64, out io.Writer, aad map[string]string, recipients []RecipientPublic) error {
	if plainSize < 0 {
		return fmt.Errorf("crypto: negative stream plaintext size")
	}
	if len(recipients) == 0 {
		return fmt.Errorf("crypto: envelope requires at least one recipient")
	}
	if aad == nil {
		aad = map[string]string{}
	}
	envID := HexEncode(RandomBytes(16))
	ephemeral, err := ecdh.X25519().GenerateKey(randReader)
	if err != nil {
		return err
	}
	dek := RandomBytes(32)
	noncePrefix := RandomBytes(8)
	hdr := StreamHeader{
		V: 2, Type: StreamEnvelopeType, Suite: SuiteHybridV1, KEM: KEMHybrid,
		KDF: KDFHKDF384, AEAD: AEADAES256GCM, ID: envID,
		Recipients: []EnvelopeRecipient{}, EphemeralX25519PK: B64(ephemeral.PublicKey().Bytes()),
		NoncePrefix: B64(noncePrefix), ChunkSize: DefaultStreamChunk, PlaintextSize: plainSize,
		AAD: aad, CreatedAt: time.Now().UTC().Format(time.RFC3339),
	}
	salt := HashSHA256([]byte("kubona-envelope-stream-v2|" + envID))
	for _, r := range recipients {
		if r.Kid == "" {
			return fmt.Errorf("crypto: recipient kid required")
		}
		xpk, mpk, err := ParseRecipientPublic(r)
		if err != nil {
			return err
		}
		ssML, mlCT := mpk.Encapsulate()
		ssX, err := ephemeral.ECDH(xpk)
		if err != nil {
			return err
		}
		info := HybridKEMInfoStream(envID, r.Kid, ephemeral.PublicKey().Bytes(), xpk.Bytes(), mpk.Bytes())
		kek, err := HybridKEMCombine(ssML, ssX, salt[:], info)
		if err != nil {
			return err
		}
		wrapNonce, wrapped, err := SealAEAD(kek, dek, streamWrapAAD(envID, r.Kid))
		if err != nil {
			return err
		}
		fp := HashSHA256(append(append([]byte{}, xpk.Bytes()...), mpk.Bytes()...))
		hdr.Recipients = append(hdr.Recipients, EnvelopeRecipient{
			Kid: r.Kid, Alg: "ML-KEM-768", EKFingerprint: HexEncode(fp[:]),
			CT: B64(mlCT), WrappedDEK: B64(wrapped), WrapNonce: B64(wrapNonce),
		})
	}
	hdr.Kid = recipients[0].Kid
	headerBytes, err := json.Marshal(&hdr)
	if err != nil {
		return err
	}
	if len(headerBytes) > maxStreamHeader {
		return fmt.Errorf("crypto: stream envelope header too large")
	}
	if _, err := out.Write(StreamMagic); err != nil {
		return err
	}
	var lenBuf [4]byte
	binary.BigEndian.PutUint32(lenBuf[:], uint32(len(headerBytes)))
	if _, err := out.Write(lenBuf[:]); err != nil {
		return err
	}
	if _, err := out.Write(headerBytes); err != nil {
		return err
	}
	buf := make([]byte, hdr.ChunkSize)
	var remaining = plainSize
	var counter uint32
	for remaining > 0 {
		want := int64(len(buf))
		if remaining < want {
			want = remaining
		}
		n, rerr := io.ReadFull(in, buf[:want])
		if rerr != nil && rerr != io.ErrUnexpectedEOF && rerr != io.EOF {
			return rerr
		}
		if int64(n) != want {
			return fmt.Errorf("crypto: input shrank while encrypting stream (%d != %d)", n, want)
		}
		nonce := streamNonce(noncePrefix, counter)
		ct, err := SealAEADWithNonce(dek, nonce, buf[:n], streamChunkAAD(headerBytes, counter))
		if err != nil {
			return err
		}
		binary.BigEndian.PutUint32(lenBuf[:], uint32(n))
		if _, err := out.Write(lenBuf[:]); err != nil {
			return err
		}
		if _, err := out.Write(ct); err != nil {
			return err
		}
		remaining -= int64(n)
		if counter == ^uint32(0) {
			return fmt.Errorf("crypto: stream chunk counter exhausted")
		}
		counter++
	}
	if plainSize == 0 {
		// Authenticate the header even for an empty payload.
		ct, err := SealAEADWithNonce(dek, streamNonce(noncePrefix, 0), nil, streamChunkAAD(headerBytes, 0))
		if err != nil {
			return err
		}
		binary.BigEndian.PutUint32(lenBuf[:], 0)
		if _, err := out.Write(lenBuf[:]); err != nil {
			return err
		}
		if _, err := out.Write(ct); err != nil {
			return err
		}
	}
	return nil
}

// OpenEnvelopeStream decrypts a stream envelope from in, writing plaintext to
// out. Wrong key/kid, tampered header/chunks, truncation, or trailing bytes
// fail closed.
func OpenEnvelopeStream(in io.Reader, recipient *RecipientKey, out io.Writer) error {
	if recipient == nil {
		return fmt.Errorf("crypto: recipient key required")
	}
	magic := make([]byte, len(StreamMagic))
	if _, err := io.ReadFull(in, magic); err != nil || string(magic) != string(StreamMagic) {
		return fmt.Errorf("crypto: not a Kubona stream envelope")
	}
	var lenBuf [4]byte
	if _, err := io.ReadFull(in, lenBuf[:]); err != nil {
		return fmt.Errorf("crypto: truncated stream envelope header length")
	}
	headerLen := binary.BigEndian.Uint32(lenBuf[:])
	if headerLen == 0 || headerLen > maxStreamHeader {
		return fmt.Errorf("crypto: invalid stream envelope header length")
	}
	headerBytes := make([]byte, headerLen)
	if _, err := io.ReadFull(in, headerBytes); err != nil {
		return fmt.Errorf("crypto: truncated stream envelope header")
	}
	var hdr StreamHeader
	if err := json.Unmarshal(headerBytes, &hdr); err != nil {
		return fmt.Errorf("crypto: invalid stream envelope header JSON")
	}
	if hdr.V != 2 || hdr.Type != StreamEnvelopeType || hdr.Suite != SuiteHybridV1 ||
		hdr.KEM != KEMHybrid || hdr.KDF != KDFHKDF384 || hdr.AEAD != AEADAES256GCM {
		return fmt.Errorf("crypto: unsupported stream envelope version/suite")
	}
	if hdr.ChunkSize <= 0 || hdr.ChunkSize > 64<<20 || hdr.PlaintextSize < 0 {
		return fmt.Errorf("crypto: invalid stream envelope parameters")
	}
	var rec *EnvelopeRecipient
	for i := range hdr.Recipients {
		if hdr.Recipients[i].Kid == recipient.Kid {
			rec = &hdr.Recipients[i]
			break
		}
	}
	if rec == nil {
		return fmt.Errorf("crypto: no recipient wrap for kid %q", recipient.Kid)
	}
	if rec.Alg != "ML-KEM-768" {
		return fmt.Errorf("crypto: unsupported recipient wrap alg %q", rec.Alg)
	}
	pub := recipient.Public()
	if rec.EKFingerprint != pub.Fingerprint {
		return fmt.Errorf("crypto: recipient key fingerprint mismatch")
	}
	ephPK, err := B64Decode(hdr.EphemeralX25519PK)
	if err != nil || len(ephPK) != 32 {
		return fmt.Errorf("crypto: invalid ephemeral X25519 key")
	}
	ephPub, err := ecdh.X25519().NewPublicKey(ephPK)
	if err != nil {
		return fmt.Errorf("crypto: invalid ephemeral X25519 key")
	}
	ctML, err := B64Decode(rec.CT)
	if err != nil {
		return fmt.Errorf("crypto: invalid ML-KEM ciphertext")
	}
	ssML, err := recipient.MLKEM.Decapsulate(ctML)
	if err != nil {
		return fmt.Errorf("crypto: ML-KEM decapsulation failed")
	}
	ssX, err := recipient.X25519.ECDH(ephPub)
	if err != nil {
		return fmt.Errorf("crypto: X25519 ECDH failed")
	}
	salt := HashSHA256([]byte("kubona-envelope-stream-v2|" + hdr.ID))
	info := HybridKEMInfoStream(hdr.ID, recipient.Kid, ephPK, recipient.X25519.PublicKey().Bytes(), recipient.MLKEM.EncapsulationKey().Bytes())
	kek, err := HybridKEMCombine(ssML, ssX, salt[:], info)
	if err != nil {
		return err
	}
	wrapNonce, err := B64Decode(rec.WrapNonce)
	if err != nil {
		return fmt.Errorf("crypto: invalid wrap nonce")
	}
	wrapped, err := B64Decode(rec.WrappedDEK)
	if err != nil {
		return fmt.Errorf("crypto: invalid wrapped DEK")
	}
	dek, err := OpenAEAD(kek, wrapNonce, wrapped, streamWrapAAD(hdr.ID, recipient.Kid))
	if err != nil {
		return fmt.Errorf("crypto: DEK unwrap failed")
	}
	noncePrefix, err := B64Decode(hdr.NoncePrefix)
	if err != nil || len(noncePrefix) != 8 {
		return fmt.Errorf("crypto: invalid stream nonce prefix")
	}
	var remaining = hdr.PlaintextSize
	var counter uint32
	readChunk := func() (int, []byte, error) {
		if _, err := io.ReadFull(in, lenBuf[:]); err != nil {
			return 0, nil, fmt.Errorf("crypto: truncated stream chunk header")
		}
		plainLen := int(binary.BigEndian.Uint32(lenBuf[:]))
		if plainLen < 0 || plainLen > hdr.ChunkSize {
			return 0, nil, fmt.Errorf("crypto: invalid stream chunk length")
		}
		ct := make([]byte, plainLen+16)
		if _, err := io.ReadFull(in, ct); err != nil {
			return 0, nil, fmt.Errorf("crypto: truncated stream chunk")
		}
		plain, err := OpenAEAD(dek, streamNonce(noncePrefix, counter), ct, streamChunkAAD(headerBytes, counter))
		if err != nil {
			return 0, nil, fmt.Errorf("crypto: stream chunk authentication failed")
		}
		if len(plain) != plainLen {
			return 0, nil, fmt.Errorf("crypto: stream chunk length mismatch")
		}
		return plainLen, plain, nil
	}
	if hdr.PlaintextSize == 0 {
		n, plain, err := readChunk()
		if err != nil {
			return err
		}
		if n != 0 || len(plain) != 0 {
			return fmt.Errorf("crypto: empty stream envelope carried data")
		}
	} else {
		for remaining > 0 {
			expect := int64(hdr.ChunkSize)
			if remaining < expect {
				expect = remaining
			}
			n, plain, err := readChunk()
			if err != nil {
				return err
			}
			if int64(n) != expect {
				return fmt.Errorf("crypto: stream chunk size mismatch")
			}
			if _, err := out.Write(plain); err != nil {
				return err
			}
			remaining -= int64(n)
			if counter == ^uint32(0) {
				return fmt.Errorf("crypto: stream chunk counter exhausted")
			}
			counter++
		}
	}
	// Reject trailing bytes after the declared plaintext length.
	var trailing [1]byte
	if n, err := in.Read(trailing[:]); n != 0 || (err != nil && err != io.EOF) {
		return fmt.Errorf("crypto: trailing data after stream envelope")
	}
	return nil
}

// DecryptEnvelopeStreamFile opens an encrypted stream from a file-path reader
// and returns the plaintext via callback writer.
func DecryptEnvelopeStreamFile(in io.Reader, recipient *RecipientKey, out io.Writer) error {
	return OpenEnvelopeStream(in, recipient, out)
}
