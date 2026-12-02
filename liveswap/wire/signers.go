package wire

// SignerKeyTypes are the key types a box's `signer` line may declare,
// in the Caddyfile a push carries to the box: the ones whose signature
// has one spelling. box/proof refuses any other when it reads the line,
// and the client's `motel signer add` before it writes one.
var SignerKeyTypes = []string{"ssh-ed25519", "sk-ssh-ed25519@openssh.com", "ssh-rsa"}

// ECDSASignerKeyTypes are the key types a signer line took until
// 2026-11-06, refused since by name: an ECDSA signature has two forms
// that verify alike, so one signed commit would have two ids
// (box/proof, ParseSigner).
var ECDSASignerKeyTypes = []string{
	"ecdsa-sha2-nistp256",
	"ecdsa-sha2-nistp384",
	"ecdsa-sha2-nistp521",
	"sk-ecdsa-sha2-nistp256@openssh.com",
}
