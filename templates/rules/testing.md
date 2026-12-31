---
trigger: always_on
description: What to test and how, in any language. Test business and security rules through public interfaces, with real collaborators.
---

# Testing rules

A test exists to protect a business rule or a security rule. A test that fails when the behavior is
still correct is a defect, because it costs time and teaches people to ignore failures.

There is no coverage target. Coverage shows which code ran, not which rule is safe.

## What to test

1. Test each rule of the docs. Examples: "a used invite token does not work again", "a reused
   refresh token revokes the whole session chain".
2. Test the failure cases of security code: wrong password, expired token, used token, wrong owner,
   missing permission.
3. Test a bug before you fix it. The test shows the bug, then the fix makes it pass.

## How to test

1. Test through the public interface: an HTTP endpoint, a public service method, or a pure function.
   Do not test private methods or the order of internal calls.
2. Assert the result that the rule is about: the response status, the fields that matter, the rows
   in the database. Do not compare a whole JSON document or a whole object when the rule is about
   one field.
3. Use real collaborators when they are fast and local: a real database in a container, a real
   password hasher. Use a fake only at a boundary that we do not own or cannot run, for example the
   system clock or an external service.
4. Do not mock our own code. A test that checks that one of our functions called another breaks
   at every refactor and does not prove a rule.
5. Make each test deterministic. Inject the clock. Do not use `sleep`. Do not depend on the order
   of tests or on data from another test.
6. Name the test after the rule, in a full sentence, for example "used invite token is rejected".
7. Build the test data with small helpers that set only the fields that the test is about.

## What not to test

- Accessors, constructors, plain data types and mapping code without logic.
- Framework behavior: that the framework injects a dependency, saves a row or shows a text.
- Configuration values and constants.
- Pixel-exact UI. A UI test checks what the user can do, not the layout.

## When to run what

These steps apply to every person and every assistant.

1. While you work, run only the tests of the part that you change.
2. Before a commit, run the check of each part that you changed once. The project instructions
   list the check of each part.
3. Do not run the check of a part that you did not change, because it costs time and finds nothing
   new. The project instructions can name a final check that runs every part, for example before
   a release.
4. If a test fails and the behavior is still correct, fix or remove the test. Do not change the code
   to please the test.

## References

- Kent Beck, "Test Desiderata": https://testdesiderata.com/
- Software Engineering at Google, chapter 12 "Unit Testing" (test behaviors through public APIs):
  https://abseil.io/resources/swe-book/html/ch12.html
- Software Engineering at Google, chapter 13 "Test Doubles" (prefer real implementations):
  https://abseil.io/resources/swe-book/html/ch13.html
