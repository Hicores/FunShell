use aes_gcm::{
    Aes256Gcm, Nonce,
    aead::{Aead, KeyInit},
};
use argon2::Argon2;

// This public synthetic vector is verified by both implementations. It is not
// an application credential, and its fixed nonce is only for format testing.
#[test]
fn go_vault_format_matches_rust() {
    let fixture: serde_json::Value =
        serde_json::from_str(include_str!("../../tests/fixtures/vault-format.json"))
            .expect("vault format fixture");
    let text = |name: &str| fixture[name].as_str().expect("fixture string").to_owned();
    let bytes = |name: &str| {
        text(name)
            .as_bytes()
            .chunks_exact(2)
            .map(|pair| {
                u8::from_str_radix(std::str::from_utf8(pair).expect("hex pair"), 16)
                    .expect("hex byte")
            })
            .collect::<Vec<_>>()
    };
    let mut key = [0_u8; 32];
    Argon2::default()
        .hash_password_into(text("password").as_bytes(), &bytes("saltHex"), &mut key)
        .expect("derive");
    assert_eq!(key.as_slice(), bytes("derivedKeyHex"));
    let cipher = Aes256Gcm::new_from_slice(&key).expect("cipher");
    let nonce = bytes("nonceHex");
    let ciphertext = cipher
        .encrypt(Nonce::from_slice(&nonce), text("plaintext").as_bytes())
        .expect("encrypt");
    assert_eq!(ciphertext, bytes("ciphertextHex"));
    assert_eq!(
        cipher
            .decrypt(Nonce::from_slice(&nonce), ciphertext.as_slice())
            .expect("decrypt"),
        text("plaintext").as_bytes()
    );
}
