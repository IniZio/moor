# EX-142 · 2 of 3 confirmed · 1 regression · do not merge

- **Checked:** build `583654a` against `main` · 9 Dec 2026 · 3rd check
- **As:** teacher Ms Chan, student Lee Ka Ming · sample school · Chrome
- **Since last check:** 142-B fixed · 142-A still failing

## Expected results of [EX-142](https://example.invalid/EX-142)

| # | Expected | Steps | Before (`main`) | After (this pull request) | Result |
|---|---|---|---|---|---|
| 142-A | A teacher can write a comment on a submitted exam paper | 1. Teacher portal → **Mock Exam Grading** → Lee Ka Ming<br>2. **Text** tool → type "Check units" beside Question 2<br>3. **Save** | 🖼<br>"Saved", comment stays | 🖼<br>"Something went wrong", comment gone | ❌ **Regression** |
| 142-B | A student sees the teacher's comments and cannot edit them | 1. Student portal → **My exams** → Mock exam 1<br>2. Click the comment beside Question 1 | 🖼<br>Paper shows no comments | 🖼<br>"Well argued" opens, no edit or delete | ✅ Pass |
| 142-C | Comments appear in the exported PDF | 1. Teacher portal → graded paper → **Export PDF** | n/a | Not run | ⚠️ **Blocked**<br>Needs: one graded mock exam in the test data |

🎬 142-A recording, 0:24

## Regression tests · 11 of 11 pass

| Area | Test | Steps | Before (`main`) | After (this pull request) | Result |
|---|---|---|---|---|---|
| Grading | A mark updates the total | 1. Open Lee Ka Ming's paper<br>2. Type "4" into **Marks** of Question 2 | 🖼<br>Total 16 / 20 | 🖼<br>Total 16 / 20 | ✅ Same |
| Grading | The paper opens on the marking screen | 1. **Mock Exam Grading** → Lee Ka Ming | 🖼<br>Paper 1 shown | 🖼<br>Paper 1 shown, new **Text** tool in the toolbar | ✅ Same, plus the new tool |
| Submissions | The list shows every submission of a mock exam | 1. **Mock Exam Grading** | 🖼<br>3 submissions | 🖼<br>3 submissions | ✅ Same |
| My exams | A student opens a graded paper | 1. Student portal → **My exams** → Mock exam 1 | 🖼<br>Paper, total 12 / 20 | 🖼<br>Paper, total 12 / 20, comment beside Question 1 | ✅ Same, plus the comment |

<details><summary>7 more, all the same before and after</summary>

Same table, 7 rows.

</details>

## Not covered

- PDF export (142-C), until the test data has a graded exam
- Browsers other than Chrome, and mobile widths
