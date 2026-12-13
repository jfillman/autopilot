# Contributing to Autopilot

Thank you for your interest in contributing.

## License

Autopilot is licensed under the [Apache License, Version 2.0](LICENSE). By submitting a
contribution (code, documentation, or other material) you agree that it is licensed under
that same license, as described in Section 5 of the Apache License. The copyright in your
contribution stays with you; you grant the project the rights the Apache License describes.
No separate contributor license agreement is required.

## Developer Certificate of Origin

Every commit you author must be signed off to certify that you have the right to submit the work under
the project's license, per the [Developer Certificate of Origin 1.1](https://developercertificate.org/):

```
git commit -s
```

This adds a `Signed-off-by: Your Name <you@example.com>` trailer to the commit message.
Use a real name and an address you control.

A check named `dco` runs on every pull request and fails if a commit you authored has no
sign-off. To fix it:

- If only the last commit lacks it: `git commit --amend --no-edit --signoff`.
- If the branch has no merge commits: `git rebase --signoff origin/main`.
- If the branch has merge commits you made, do not rebase it: a rebase drops merge
  commits, and with them any conflict resolution they hold. Rebuild the branch from
  `main` with signed-off commits, and check the result before you push.

Then push with `--force-with-lease`. Merge commits that GitHub creates (merging a pull
request, or updating its branch) and commits made by bot accounts are exempt. A merge you
make yourself is checked like any other commit: use `git merge --signoff`.

## Third-party code

Do not copy code into this repository unless its license is compatible with Apache 2.0
(for example MIT, BSD, Apache 2.0). Keep the original copyright notice, and record the
source and license in the NOTICE file when the upstream license requires attribution.

## Work done for an employer

If you contribute as part of your job, make sure your employer permits it. Many employment
agreements assign work-related inventions to the employer; a contribution made on company
time or equipment may need your employer's written approval.

## Proposing changes

1. Open an issue describing the change you have in mind, unless it is trivial.
2. Fork the repository and create a branch from `main`.
3. Keep commits focused and signed off.
4. Open a pull request and describe what changed and why.
