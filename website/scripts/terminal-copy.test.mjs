import assert from 'node:assert/strict'
import { test } from 'node:test'
import { commandsOf } from '../src/plugins/terminal-copy.mjs'

test('the commands of a terminal come without the prompt and without the output', () => {
  const code = '$ nudge sync\n\nbuild   done   8.0s\n$ nudge test --all\ntest   done   2.1s'
  assert.deepEqual(commandsOf(code), ['nudge sync', 'nudge test --all'])
})

test('a dollar sign inside a command or inside the output is not a prompt', () => {
  assert.deepEqual(commandsOf('$ echo $HOME\nfile:1:8  error: $HOME is not a value\n  run ls $HOME'), ['echo $HOME'])
})

test('a terminal with only output has no command', () => {
  assert.deepEqual(commandsOf('file:1:1  error: check has no timeout'), [])
})
