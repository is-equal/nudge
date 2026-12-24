import { existsSync, readdirSync } from 'node:fs'
import { join, sep } from 'node:path'

/** The path of each file of a folder and of the folders in it, with "/" on every system. */
export function listFiles(folder) {
  if (!existsSync(folder)) return []
  return readdirSync(folder, { recursive: true, withFileTypes: true })
    .filter((entry) => entry.isFile())
    .map((entry) => join(entry.parentPath, entry.name).slice(folder.length).split(sep).join('/'))
    .map((path) => path.replace(/^\//, ''))
}
