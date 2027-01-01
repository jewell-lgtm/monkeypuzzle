# Run one review cycle

One agent owns the entire cycle, from reviewing the piece to making and
verifying fixes. Run one cycle per assignment.

1. Read the piece's handover and the repository rules. Review the diff against
   the piece's base for missing requirements, defects, regressions, and gaps in
   test coverage. Classify each finding as high, medium, or low severity.
2. Fix every high- and medium-severity finding and add or update tests to cover
   the fixes. If a finding remains unresolved, record what is left and why.
3. Run the repository's build, vet or lint, and test commands on the resulting
   changes. Include any additional checks required by the handover.
4. Commit any fixes on the piece's branch so the next cycle reviews them, unless
   the handover says otherwise. Keep `.DONOTCOMMIT/` out of the commit. Push only
   if the handover asks for it.
5. Write the verdict to `.DONOTCOMMIT/review-cycle-<n>.md`, using the current
   cycle number for `<n>`. List findings under High, Medium, and Low. For each
   finding, record what was fixed and tested or what was left and why. Record
   whether code changed during the cycle, and list each check command and its
   result, including failures and checks that could not run.
6. Record whether another cycle is needed. Another cycle is needed if any high
   or medium findings remain, code changed during this cycle, or any required
   check failed or could not run. The pull request can be marked ready when a
   cycle ends with no remaining high or medium findings, no code changes during
   the cycle, and all required checks passing. Stop after writing the verdict.
   Never merge.
