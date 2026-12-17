"""Fails when a skill of the kit breaks the Agent Skills specification (agentskills.io).

It reuses the doctor's checks, so the kit and the projects follow the same rules.
Run from the repository root: python3 scripts/check_skills.py
"""
import sys
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent.parent / 'skills' / 'doctor' / 'scripts'))
import doctor  # noqa: E402


def main() -> int:
    failed = False
    for folder in sorted(p for p in Path('skills').iterdir() if p.is_dir()):
        for problem in doctor.skill_problems(folder) + doctor.skill_risks(folder):
            print(f'{folder}: {problem}')
            failed = True
    return 1 if failed else 0


if __name__ == '__main__':
    sys.exit(main())
