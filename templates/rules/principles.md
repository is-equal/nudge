---
trigger: always_on
description: Principles of readable code in any language, such as guard clauses, one job per function, data first and visible side effects.
---

# Principles of code

These principles apply to all code, in any language or technology. Each language applies them in
its usual form. The other rule files next to this one give the rules for one topic.

Code must be easy for a person to read and change. Short or careless code is not the goal.

1. A person reads it fast. The main flow reads from top to bottom, as a list of steps.
   - Use a guard clause: examine a failure or a special case first, and give back a value in that
     step. The main flow then stays at the first level of the function.
   - Do not put the main flow in an `else`. When the two branches of an `if` are two ways to get the
     same result, put each way in its own function.
2. A function does one job and has few paths. Measure the complexity, not the length.
3. Data first. Give the data a clear form, and keep each state in one place.
4. Side effects are visible. Most code calculates and gives back a result. Few functions, with clear
   names, change state or an external system, for example the database, a file, the network or the
   device.
5. A small interface hides the work. The caller does not have to know how the work is done.
6. No code for a future need. A copy is cheaper than the wrong abstraction.
7. Easy to remove. One feature is in one place. Remove code that nothing uses.
8. Follow the usual form of the language. The principles tell what to do. The language tells how.
9. A comment must give a value that the code cannot give. A comment that is not necessary makes the
   code harder to read.
   - Write a comment only for a fact that the code and the names cannot show: the reason, a trap, a
     fact of a platform, the source of a number, or a contract.
   - Do not write a comment that tells the same as the code or a name, the history of a change, or a
     section banner (for example `// ---- Files ----` or `# ==== Build ====`). The names and the
     order of the functions show the parts of a file. If a file must have sections to be clear,
     divide it into files.
   - Do not keep code that is in a comment. Git keeps the history.
   - If you remove a comment and the code is as clear as before, remove the comment.

When corrections continue to add cases, change the structure. Do not add one more case.

## References

- Rich Hickey, "Simple Made Easy": https://www.infoq.com/presentations/Simple-Made-Easy/
- John Ousterhout, A Philosophy of Software Design: https://web.stanford.edu/~ouster/cgi-bin/book.php
  and the talk https://www.youtube.com/watch?v=bmSAYlu0NcY
- Gary Bernhardt, "Boundaries": https://www.destroyallsoftware.com/talks/boundaries
- John Carmack on inlined code: http://number-none.com/blow/john_carmack_on_inlined_code.html
- Mike Acton, "Data-Oriented Design and C++": https://www.youtube.com/watch?v=rX0ItVEVjHc
- Sandi Metz, "The Wrong Abstraction": https://sandimetz.com/blog/2016/1/20/the-wrong-abstraction
