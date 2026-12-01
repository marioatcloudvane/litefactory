# Research questions — #1582

### Q-01 When the owner names a commit (e.g. after a squash merge), what must it prove?
- a) It must be an ancestor of the feature-branch head; the record marks it "owner-named commit". (recommended — matches the issue text, keeps the owner able to recover from squash merges, Validate still tests everything)
- b) Only the story branch head is accepted; no named commit.
- c) Named commit must also contain every file change of the story branch (tree comparison).
Recommendation: a. depends on: none. Status: **assumed** — the issue already says "(or a named commit)".

### Q-02 Should a non-owner get a refusal reply?
- a) Only grantees with an access grant get one refusal; strangers stay silent. (recommended — the factory never answers strangers today)
- b) Every non-owner gets a refusal.
Recommendation: a. depends on: none. Status: **assumed**.

### Q-03 After acceptance, should Implement finish on its own or wait for `/implement`?
- a) Factory wakes the coordinator itself; Implement finishes if nothing else is parked. (recommended — the issue says "Implement completes once all stories are delivered")
- b) Owner posts `/implement` to continue.
Recommendation: a. depends on: none. Status: **assumed**.
