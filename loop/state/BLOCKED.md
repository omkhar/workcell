# Blocked

Units the loop has marked `[!]`, because they failed three times or need something only the maintainer can give.
One entry per unit: what is needed, why, and what would unblock it. An entry that says only
`needs the maintainer, see the run's transcript` stands for anything that cannot be said in public, or that only the
maintainer has: a credential, a purchase, a legal reading. The loop has halted with the reason `needs-you`. The detail
is in the transcript of the run that logged it, never here.

When it is resolved, delete the entry, and in `PLAN.md` set the unit back to `[ ]` and its `tries` back to 0. Rewrite or
split the unit if it was too big or too vague. Land both files with `land.sh`.

## S-1017: the fourth sweep confirmed findings at medium (SPEC S8)

Needed: the maintainer's decision on a design question. Nothing here is private, and no credential, purchase or
legal reading is asked for, so this is not `needs-you`.

Why: sweep 4, the one further sweep that the signed change of 2026-11-26 allowed after ADR-006, confirmed eight
mediums and no high: C87, C88, C90, C91, C92, C93 and C98, all fixed with their tests in the suite, and C89, which
is open. Its three lows (C94, C95, C96) are fixed too, and every `S-F` unit is `[x]`. But the accept line asks for
a sweep with nothing confirmed at medium or above, and S8 says that when the allowed sweep fails that condition
the loop stops again. So, as the unit line says, the loop sets the sweep count to 4, marks S-1017 `[!]`, resets
nothing and calls no fifth sweep. R-5, S-1018 and H-1019 wait behind it. The section
`S-1017: sweep verdict, sweep 4` of `FINDINGS.md` holds the table, the place of each medium and the open rows.

What is open: C89 (I5 and A4) has no patch. `docs/adr/007-issued-credentials.md` is proposed and recommends no
check, the duty stated in the documents and a new row in SPEC section 2, so that C89 would be accepted and not
fixed; its test waits under `escape/_pending/S-F76/`. S7 asks for every medium fixed before cutover, so only the
maintainer can settle C89. `PARKED.md` holds `S-F77 not closed`, a nested gitfile whose target lies beside it,
which meets R2 by a reviewer's run and has no verifier's ruling, and `S-F71 not closed`, two clauses with no
reproduction. Product and test code have no line of room.

What would unblock it: the maintainer decides ADR-007 (accept it and add the SPEC row, or choose another option
and add the unit that builds it), decides whether `S-F77 not closed` becomes a unit, a design or accepted risk,
and decides whether the trend of 21, 8, 18 and 8 confirmed at medium or above warrants one more sweep or the
report as it stands. Setting S-1017 alone back to `[ ]` repeats this verdict, because the count stays at 4 and
the accept line is still not met. So the decision lands as a signed change: new or rewritten units, any audit
units to run again set back to `[ ]`, and this unit's line saying what it must then show.
