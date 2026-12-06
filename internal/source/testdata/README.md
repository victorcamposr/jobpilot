# Fixtures

Real responses of each board, recorded once with curl and trimmed to a few
jobs so the parsers are tested against what the boards actually send.

Before committing a new recording:

- replace e-mail addresses and phone numbers in descriptions with
  `jobs@example.com` and `+00 00 0000-0000`;
- replace GitHub user logins with `example-user`;
- RemoteOK embeds the caller's IP address, base64-encoded, in an anti-spam
  "tag" inside each description: replace it (these files use `2001:db8::1`,
  the documentation prefix).
