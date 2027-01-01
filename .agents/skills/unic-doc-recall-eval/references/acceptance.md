# Paired acceptance for architecture and contracts

Use this protocol when a formal pass or fail decision is requested. It measures a reader using the same offline search on two document collections. Ordinary edits use the [affected questions](../SKILL.md#choose-the-scope). A short-answer test cannot establish the quality of an unassisted explanation, a code change or a whole repository.

## Define the sample

1. Record the starting commit before editing. Inventory substantive corrections and changed pages independently of the questions. Review the mapping with the diff, including untracked files. Count only edits to link targets as exemptions.
2. Choose 12 core tasks, 10 changed-topic tasks, 6 historical failures and 6 false-premise or insufficient-information tasks. Ask for discrete facts needed for a realistic decision. Include cross-page constraints and avoid supplying answers in field labels.
3. Have an independent author prepare 6 additional tasks as a private JSON array and send only the file digest and validation counts to the editor. Keep them out of previews, development tests and the repository. Assemble them programmatically. After unsealing, use fresh holdouts for the next experiment.
4. Check the expected values against implementation, tests or independent policy. A matching source excerpt demonstrates presence only. Inspect reused excerpts for unrelated limits, units and behavior. For derived counts, identify the inputs and calculation. For negative claims, record where you looked and why the available evidence supports the conclusion. Resolve conflicting documentation and scoring keys. For a verified implementation discrepancy, identify the requirement and observed behavior on the authoritative page and record the affected revision, reproduction, evidence, impact and separate follow-up in the report. Keep the contractual requirement intact. A documented implementation defect remains open until a separate fix is verified.
   Before freezing, the author and a separate reviewer check each sealed task. Verify that every field is asked for, the excerpt establishes its answer and the proof refers to the same operation, scope and units. A handler for reversing a selection cannot establish the minimum for submitting it. The reviewer sends corrections privately to the author and reports counts and the final digest to the editor. Neither sees retrieval results. Review the tasks again after unsealing. Record faulty examples alongside the result and keep their original scores.
5. Select the [low-cost evaluator](../SKILL.md#choose-the-evaluator-before-red) once. Use at least 160 assertions in total. Designate at least 12 high-risk tasks before freezing. Run each of those twice in each phase and all others once. With 12 high-risk tasks this requires 52 readers per phase. Record a reader budget for the full experiment, including failures. Start with one pair. Before spending more, identify a specific defect, check the fix on disclosed examples offline and record the added cost and stopping condition. Keep a cumulative count across attempts.

## Plan format

Use a private directory under `.artifacts/`. `plan.json` contains the following top-level fields. All paths are relative to the repository root. Assertion references use the task ID and a one-based ordinal, for example `K01.2`.

| Field | Contents |
|---|---|
| `base`, `model`, `effort` | Full starting commit, explicit model ID and effort |
| `retrieval` | Optional. Default `passages` for one search, `followup` for up to two searches, `linked` for up to three, `semantic`, `packed` or `bounded` for up to four, or `files` for a whole-file control. |
| `questions` | Ordered task objects including the unchanged private array entries |
| `holdout_sha256` | SHA-256 of the original private array file, including whitespace |
| `literal_holdouts` | Optional. Set to `true` before commissioning an exact-value sample. Require every holdout answer to occur as a whole token in both its document excerpt and its independent proof. |
| `critical` | Unique task IDs for the high-risk repeats |
| `corrections` | Independent list of corrected claims and other rules being checked |
| `rules` | Map each listed claim to a specific assertion reference |
| `reviewed` | Object mapping link-only pages to review reasons, or `{}` |
| `routes` | Nonempty list of `[index path, target path, anchor without # or empty string, task ID]`. Each destination must contain at least one primary evidence excerpt for that task. An empty anchor checks the whole page. A heading includes its child sections. |
| `shared` | Map each cross-page assertion reference to at least two `{page, text}` excerpts on distinct pages, including the authority |

Example task using illustrative paths and values. Replace the example with excerpts from the actual documents and independent sources.

```json
{
  "id": "K01",
  "group": "core",
  "prompt": "When a review is pending, can the host start work? Which method approves it and which status signals a stale review?",
  "fields": ["Start before approval", "HTTP method", "Stale status"],
  "facts": [
    {"value": "no", "page": "docs/contracts/reviews.md", "text": "Wait for approval.", "proof": ["host/review.go", "if !approved {"]},
    {"value": "POST", "page": "docs/contracts/reviews.md", "text": "POST /reviews", "proof": ["host/routes.go", "POST /reviews"]},
    {"value": "409", "page": "docs/contracts/reviews.md", "text": "409 for stale review", "proof": ["host/review_test.go", "wantStatus: 409"]}
  ]
}
```

Use unique IDs and prompts. Groups are `core`, `topic`, `history`, `negative` and `holdout`. Each task needs at least three fields and one fact per field in the same order. Specify units in the question and field label. Use one unambiguous short value per answer, such as `4096`, `0.01`, `POST` or a route. Split lists and ranges into individual fields. Ask for a method name or a type separately. A key that contradicts the answer format invalidates both phases. Catch these errors with `validate_answer_key` before sealing. Use `unknown` for absent information and `conflict` for irreconcilable evidence. A documented limit on scope can support an `unknown` answer.

Each `proof` is a repository file and an exact excerpt from that file. Use source, tests, workflow definitions or root `AGENTS.md`. Each `text` is an exact excerpt from the designated candidate page. Optional `aliases` list acceptable answer spellings, `equivalent` lists alternate excerpts on that page, and `before` lists `[old path, equivalent old excerpt]` pairs for rewritten or moved baseline evidence. Freeze genuine equivalences before running. The baseline also accepts the same literal text on an older page.

For yes/no judgments the scorer also accepts `true`/`false`, ignoring case. For literal settings and identifiers, use the exact case-sensitive value as the expected answer and omit judgment aliases. Mark a relative path with `"format": "path"` so that slash-separated text is recognized as one path.

For a literal sample, choose distinct values within each question with the same spelling and units in both sources. Start with a concrete scenario and include each field label verbatim in order in the question. Keep expected values and their aliases out of it. Search receives the question alone. Use a unique operational condition for each field. The checks reject missing or reordered labels and labels distinguished only by common ordinals. Do not demand an arbitrary subset or impose a hidden order on a set.

Before seeing the key, the reviewer answers each field from the named operation and checks for other valid answers. Compare that answer with the key, including the requested type, units and direction of the operation. Reject partial MIME types and path fragments. A deferred result cannot answer a question about failure. A display icon and an action icon can have different allowed values. Rewrite ambiguous questions privately before freezing. If discovered after the run, preserve the original score and disclose the defect separately.

This sample measures extraction of exact values. Retain conditional reasoning, implicit rules, negative cases and cross-page tasks elsewhere in the plan. Record this restriction when reporting results. A token match still needs review for scope and meaning.

The independent author and reviewer run the following check privately from the repository root. It reports faulty fields together without retrieving passages or starting a reader. Omit `--literal` for a nonliteral set. Share only the counts and final digest with the editor until unsealing.

```bash
python3 -B .agents/skills/unic-doc-recall-eval/scripts/acceptance.py \
  .artifacts/docs-acceptance/private/holdout.json --literal \
  --review-copy .artifacts/docs-acceptance/private/questions-only.json
```

Give only the review copy to the independent reviewer first. It contains questions, fields and source paths. Have the reviewer record their answers before comparing with the private key. Omit `--review-copy` for later validation. Never pass either private file to readers.

## Run and replay

Run from the repository root with Python 3.9 or later. The supplied runner requires an authenticated Codex CLI with JSON events, structured output, a read-only sandbox and locally retained session logs. If these are unavailable, record the missing evidence and run the offline checks. Keep raw logs private.

```bash
scripts=.agents/skills/unic-doc-recall-eval/scripts
work=.artifacts/docs-acceptance
pair="$work/pair-001"
python3 -B "$scripts/test_acceptance.py"
go run ./tools/docscheck
python3 -B "$scripts/experiment.py" freeze "$pair" \
  --plan "$work/plan.json" --holdout "$work/private/holdout.json"
python3 -B "$pair/frozen-scripts/experiment.py" preflight "$pair" > "$pair/preflight.json"
python3 -B "$pair/frozen-scripts/experiment.py" run "$pair" --phase red --jobs 4
python3 -B "$pair/frozen-scripts/experiment.py" run "$pair" --phase green --jobs 4
python3 -B "$pair/frozen-scripts/experiment.py" grade "$pair" > "$pair/results.json"
```

`freeze` checks the independent author's digest, the plan, source excerpts, routes, shared claims, page sizes and links. It snapshots the starting commit and current Markdown under `docs/architecture` and `docs/contracts`, the plan, proof locations and runner. Record the printed lock digest separately. Check the candidate against a clean diff at the intended revision. The program cannot detect a correction omitted from both the inventory and its mapping.

After freezing, `preflight` reports how much evidence a perfect reader could cite from the retrieved passages. It shows only aggregate counts for the full set and the holdouts. Search sees only the question. The check uses the same repeat counts and evidence thresholds as grading. Exit 2 means the experiment cannot proceed. Save the `INCOMPLETE` output from `grade` with the lock and report this attempt. `run` repeats the check before spending reader tokens. Diagnose missing passages on disclosed examples before changing the documents or search. Keep revealed questions as regression tests. Never replace a question just because it failed. Passing this check says nothing about how a reader will answer.

`required` gives the minimum integer counts for the frozen sample. With 40 questions, 52 responses and 269 weighted assertions it requires 38 fully supported tasks, 51 fully cited responses, 264 supported assertions and 261 correct values. `shortfall` counts gaps in retrievable evidence and critical or negative tasks lacking evidence. It omits correct values because those require real answers.

Treat even aggregate holdout feedback as information about the sample. Set a stopping point for offline trials as well as a reader budget. Prefer selecting the retrieval method on disclosed examples and checking it on a separate set of real tasks before a single sealed evaluation. If the same sealed sample has already influenced method selection, disclose how many versions saw its results. Keep the original failure visible. Replaying an unchanged snapshot checks reproducibility and provides no new independent sample.

Each sample starts in a new conversation outside the repository. The initial lookup ranks passages by terms, headings and link text on each snapshot using the question alone. In default mode it gives the reader the question, field labels and up to four numbered passages. The shell is disabled. Any tool call invalidates the run. Count automatic lookups separately from reader commands, which must be zero. The runner enforces this budget. A low command count alone cannot establish improved navigation.

Use `followup` for a separate comparison when ordinary questions miss important sources. It preserves the initial passages. A direct menu request, a single named section or three distinctive terms already visible in the first results can stop the search. A distinctive term is an ASCII query term in 1–11 indexed regions. Otherwise a second search ranks short spans of body text and enclosing headings, including translated terms. It adds at most one nonoverlapping passage per page, up to four passages of at most 3,600 characters each. It drops matches below half of the best regional score. Each search uses only the question and that phase's documents. Count every search, including empty results. Replay checks each command, output and the complete reader input.

Use `linked` when evaluating cross-references. If the first two searches still leave fewer than three distinctive terms visible, the third lookup ranks link destinations using the link text, heading fragment and surrounding line. It also considers body matches adjusted for the number of terms in the region. This lookup adds at most four passages of up to 2,400 characters each, skipping lines already shown. The initial stop conditions still apply. A query derived from a link's surrounding text measures navigation within a document collection. It is not independent evidence of how a user will phrase a question.

`semantic` adds one local search to `linked`. When a direct route or distinctive terms stopped the first search, it considers the four nearest regions and adds at most one passage of 1,200 characters per page. For a broader question it considers the 36 nearest regions and can return two disjoint passages per page, each at most 4,800 characters. Both paths return at most four additional passages and skip lines already displayed. A blank query skips the encoder. It costs extra indexing time and reader tokens. Prefer a simpler mode unless independent examples warrant the overhead.

`packed` preserves the same candidate lines as `semantic`. For queries that use all four searches, it combines touching ranges on each page. The replay transcript groups each combined excerpt under the earliest contributing search. It records all four searches even when a group ends up empty. A combined excerpt can exceed the limit of an individual source passage.

Only vacant slots in the fourth group can add material. The same query vector ranks up to 48 section links by destination topic, link text and heading. Starting at the first unseen nonblank line of each section, add at most 2,400 characters per slot, skipping previously displayed lines. Merge adjacent ranges again. Each group still returns at most four excerpts. Shorter searches are unchanged. Compare against `semantic` on the same snapshots and report added reading alongside new evidence.

`bounded` adds a local cross-reference expansion to `packed` for two to
four searches. It ranks section links visible in the results by query overlap
with their label, source line, heading and first eight section lines. Earlier
searches have more weight. It follows one hop and adds at most two excerpts.
The combined extra body text is capped at 5% of the original rendered
characters or 3,200 characters, whichever is smaller. Each excerpt has a
1,800-character ceiling. These limits exclude the new citation headers.

The transcript keeps every search and groups touching lines with their
earliest source. Check slot capacity after merging each proposed excerpt.
A link can complete a partial section even when all slots are occupied.
Count intervening blank lines against the reading budget. New, disjoint
excerpts fill unused slots starting with the last group. Count each
original search even if merging leaves a group empty.
Compare with `packed` on the same examples. Check replay, original line
retention and actual input tokens before deciding whether to use this mode.

### Optional semantic search

For `semantic`, `packed` and `bounded`, use the same environment to freeze, preflight, run and grade both snapshots. Other modes work with the Python standard library. Provision the two public files once in a new local directory. Set `UNIC_DOC_ENCODER` to use an existing copy. The runner checks file hashes, library versions and the frozen per-phase indexes, including the link vectors for `packed` and `bounded`. It performs the encoding locally on the CPU. It never uploads questions or documents to a search service.

```bash
export UNIC_DOC_ENCODER="$work/e5-small"
mkdir -p "$UNIC_DOC_ENCODER"
source_url=https://huggingface.co/intfloat/multilingual-e5-small/resolve/614241f622f53c4eeff9890bdc4f31cfecc418b3/onnx
for name in tokenizer.json model_qint8_avx512_vnni.onnx
do
  test -f "$UNIC_DOC_ENCODER/$name" || curl --fail --location \
    "$source_url/$name" --output "$UNIC_DOC_ENCODER/$name"
done
export TOKENIZERS_PARALLELISM=false VECLIB_MAXIMUM_THREADS=1
uv run --no-project --with onnxruntime==1.32.0 --with tokenizers==0.21.4 \
  --with numpy==2.6.0 python -B "$scripts/experiment.py" freeze "$pair" \
  --plan "$work/plan.json" --holdout "$work/private/holdout.json"
```

Use the same `uv run` prefix for subsequent commands with the frozen `experiment.py` and add `--offline` after `run` to reuse the prepared environment. Only the isolated reader stage needs its configured model provider. This encoder does not select or replace the low-cost reader.

### Compare modes

Section reads include nested headings and stop before the next heading of
equal or higher rank. A visible heading alone does not count as reading
its descendants. Each parallel reader uses the vector for its own query,
even when readers share an encoder.

Freeze one mode for both phases. Compare the additional reading and evidence on disclosed questions and an independent set of examples before spending reader tokens. Keep results from different modes separate. Measure actual input tokens on both sides. An offline estimate is useful for budgeting only.

The lookup keeps the full query when its clauses would fill all the passage slots. For weak matches it searches nearby body terms. For a single topic with a strong match it can add one passage favoring words missing from the first result. A Chinese-to-English glossary helps match Chinese questions to English specifications. Test punctuation variants and questions without exact identifiers on disclosed samples. Record both the extra reading and the number of additional questions supported.

When fewer than six distinct English or technical terms match, or a missing phrase occurs elsewhere on a selected page, the lookup also reads across section boundaries. It shares the context allowance among the passages. If a slot remains, it can include a separate section of a selected page where at least two uncommon code identifiers occur together. This can uncover a prerequisite placed just before a heading or the signature table for an API. Measure the extra context on the same public questions before applying it to a sealed set.

When there is still room, the lookup ranks individual clauses separated by commas or question marks. A strong match in an unseen section can fill a remaining slot. The full question and the four-passage limit stay in effect.

For questions without a distinctive identifier, the last pass ranks topics by page title, directory descriptions, headings and nearby words. It can match translated terms to parts of a code name, such as `MemoryLimit` for 内存限制. It merges overlapping ranges, can replace up to two weaker passages with other relevant pages, and keeps the four-passage limit. Measure the extra text on disclosed samples with identifiers removed as well as on the original prompts.

The search can join nearby excerpts and follow links one level from a retrieved section to the relevant specification. A unique menu label used as the entire query goes straight to its destination. If the query separately mentions a page name and a matching section title, an unambiguous pair reserves a passage for that section. A page name on its own takes priority over a second passage from a repeated source. Score destination coverage separately from the presence of the required evidence. Matching an index label or heading shows that a route works when requested by name. It gives no guarantee that a reader using different words can find it.

Check sensitivity to wording on public examples before freezing. Compare original questions with short descriptions of the same problems that omit section names and use ordinary language. Record pages found, evidence shown and displayed characters separately. English questions can also retrieve inflected forms and related Chinese terms from the glossary. Check whether the extra context displaces an explicit source. Keep these exploratory measurements separate from the paired score.

Use the optional `files` control to isolate document selection from excerpt selection. Run the same search, then supply the complete contents of each selected file once, still at most four sources. Never add a page. Review public input sizes before electing this mode. It can be much more expensive than `passages` and may exceed a reader's context limit. Record a truncated request as incomplete. Freeze the mode with the plan. Report a separate result and cost for each mode. A whole-file pass cannot establish a passing result with short excerpts.

Freeze the glossary and ranking code with the other scripts. Report any earlier checks on a still-sealed set. If the evidence check fails, preserve the failed lock, develop against previously disclosed examples and keep the original sealed tasks unchanged until the reader run. Do not inspect the hidden tasks to tune the search.

Scoring uses short answers and cited page numbers. It requires the exact evidence to appear on a cited page in the text delivered to the reader. Inspect ambiguous excerpts manually. When a page contains several matching passages this checks the page citation, not the exact line the model relied on.

Before starting readers, `run` verifies the baseline, candidate and independent sources. It replays all existing records across both phases and stops on incomplete, unexpected or invalid samples. Only verified samples are skipped. A full candidate run requires the complete baseline. `run --only K01 T01` requires the matching baseline repetitions before running those candidate tasks.

If a reader fails validation, the runner cancels queued work and waits for active readers to finish. Preserve partial attempts, raw failures and the lock. Do not rerun a failed sample to improve its score. For a changed plan, reader, search or document collection, start a new pair and disclose the earlier result. Replay checks the frozen programs, current candidate, independent sources, request, command outputs, model, session identity, token usage and final answer. It issues no new model calls.

## Decide and report

| Metric | Required result |
|---|---|
| Changed substantive pages and inventoried claims assigned | 100% each |
| Tasks with every field correct and supported in every repeat | At least 38 of 40 |
| Samples citing all authorities and assertions with necessary evidence | At least 98% each |
| Correct atomic answers across all attempts | At least 97% |
| Critical tasks and negative tasks | All pass |
| Incorrect affirmative claims or extra answers | Zero |
| Median input per reader | At least 30% below baseline |
| Total input and median search count | Total no higher than baseline and median at most 4 |
| Missing telemetry, leakage, known contract discrepancies left unclassified or undocumented, broken local links and living pages over 800 lines | Zero |

`PASS` (exit 0) requires all automated checks. `FAIL` (exit 1) reports a measured miss. `INCOMPLETE` (exit 2) identifies missing or inconsistent inputs, isolated-reader violations or an unverifiable run. Only accept after independent semantic review, the offline controls and `docscheck` also pass. Record outstanding freshness warnings separately.

The [offline controls](../scripts/test_acceptance.py) include an unchanged passing case and eight faults. They remove a rule, change a number, contradict a second copy, remove an index link, append a false claim, access an answer key, drop telemetry and omit a new page. They exercise known excerpts and routes. Inspect the rest of the diff for contradictions the fixtures cannot detect.

Publish counts by group, repeats, misses, worst input, total and cached input, output and lookup counts alongside model and revision. Distinguish missing passages, uncited evidence, incorrect answers and incomplete execution. Report holdout results separately. Keep exploratory runs and assisted retrieval results separate. Token counts alone do not establish a dollar cost.

For a halted preflight, show the required count, the maximum reachable count and the gap for each failed check. Mark accuracy, actual citations and reader input savings as unmeasured. Count the reader calls actually made, including zero. Keep previous paired results under their original revisions and identify estimates based on public examples. Never substitute them for observations on the candidate.
