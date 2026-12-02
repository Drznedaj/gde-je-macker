# ADR 0006: Microchip number: keyed hash only

Status: accepted (2026-12-02, by owner; story 035).

## Context
A microchip holds only a 15-digit number (ISO 11784/11785). The owner's details live in the vet registry; we never fetch or store them. A chip number is still a strong identifier of one pet, and 15 digits are easy to brute-force, so a plain SHA-256 would not protect it.

## Decision
1. **Public:** every post shows `chipped` = yes / no / unknown (text, not colour alone).
2. **Private:** the chip number is optional, accepted only with `chipped = yes`, and must be exactly 15 digits after removing spaces (else 422 without echoing the value). It is never public, never in an API response, log or fixture, and never stored in plain text.
3. **Storage:** only `HMAC-SHA256(CHIP_HMAC_KEY, digits)` in `posts.chip_hmac` (bytea). The key comes from the environment (at least 32 bytes). The server refuses to start without it unless ENV is explicitly development or test, which use a fixed public dev key (an unset ENV does not, and the dev key is refused as a real key). Never rotate the key after launch without rehashing (stored hashes would stop matching), and never commit it.
4. **Matching:** when a post is created or its number is set, a publicly listed lost post and a publicly listed found post (active, moderation pending or approved, the public listing filter) with the same hash match; the owner-only notice in the manage views uses this. The owner **push** is gated on both posts being moderation-approved and goes once per lost/found pair (`chip_match_notified`, post ids only). Until a moderation pipeline exists the push does not fire; it will fire on approval (the approve step calls the match routine; backlog). The owner of the lost post gets the existing per-post owner push (payload carries no chip data and no id of the other post), and both manage views list the other post. Nothing about a match is public.
5. **Claim check:** a message to a found post may include a chip number. The server compares its HMAC with the post's and stores only the boolean `post_messages.chip_verified`. The sender is not told the result. Limit: 5 chip attempts per post per sender (salted in-memory IP hash, same limiter family as messages) per day, then 429.
   **Setting a number is limited too,** because the manage view shows matches and would otherwise let an owner test guessed numbers: 5 sets per sender per day (creates and edits together) and 3 per post per day, then 429.
6. **Lifetime:** `chip_hmac` is cleared when a post is reunited and disappears with the row on deletion or retention sweep. A kept reunited post never keeps it (table CHECK).
7. The manage `GET` sends `Vary: X-Manage-Token` and `Cache-Control: private, no-store` for a valid token, because it now carries match data.

## Why
A keyed hash lets the server compare numbers without being able to list them: someone with only a database dump cannot test chip numbers without the key. The 5-per-day limit keeps the claim check from becoming an oracle for guessing chips of found pets, and hiding the result from the sender removes the instant feedback.

## Consequences
- A leak of both database and key would allow testing guessed numbers; it still would not reveal owner data, because we hold none.
- No registry lookup (Uprava za veterinu) is built or planned here.
