/*
Copyright (C) 2023-2026 QuantumNous

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as
published by the Free Software Foundation, either version 3 of the
License, or (at your option) any later version.

This program is distributed in the hope that it will be useful,
but WITHOUT ANY WARRANTY; without even the implied warranty of
MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
GNU Affero General Public License for more details.

You should have received a copy of the GNU Affero General Public License
along with this program. If not, see <https://www.gnu.org/licenses/>.

For commercial licensing, please contact support@quantumnous.com
*/
import type { TFunction } from 'i18next'

export const HOSE_USE_RELEASE = {
  version: '1.0.4',
  skillDownloadUrl:
    'https://hqdtc.oss-us-west-1.aliyuncs.com/hth-skills/hose-use/skill/hose-use.zip',
} as const

export function buildHoseUseInstallPrompt(t: TFunction): string {
  return [
    t(
      'Please help me install hose-use (Hose Expense Management Skill) on this computer in a user-level skills directory recognized by the current Codex, so I can use it across projects.'
    ),
    `${t('Installation package download URL:')}\n${HOSE_USE_RELEASE.skillDownloadUrl}`,
    t('Release version: {{version}}', { version: HOSE_USE_RELEASE.version }),
    t(
      'Please directly perform all checks, downloads, installation and offline validation that you can complete, following these requirements:'
    ),
    `1. ${t('First confirm that the current Codex is running on Windows and check for an available Python 3 command. The currently recommended user-level skills directory is .agents/skills under the user home directory. On Windows, this is normally %USERPROFILE%\\.agents\\skills.')}`,
    `2. ${t('Check whether a hose-use Skill is already installed. If the current Codex has explicitly recognized another compatible user-level skills location, confirm that location first; do not install the same Skill in multiple directories. Keep an existing installation when the version and contents match. Before updating, back up the existing directory outside locations scanned by Codex; do not place backups in active skills directories such as .agents/skills, where they could be recognized as the same Skill.')}`,
    `3. ${t('Finally report the actual installation directory, Skill version, download check results, Python version, offline validation results, whether an older version was backed up, and any unfinished steps. Codex usually discovers newly added Skills automatically. In the CLI or IDE, check with /skills or $hose-use; in the desktop client, look in the Skills sidebar. If the current session does not show it, follow the instructions for the current client and restart Codex if necessary.')}`,
    `4. ${t('Give me an example I can send after installation, such as: Use $hose-use to view my pending approval documents.')}`,
    t(
      'If the current session cannot access the network, operate on local files or write to the user-level skills directory, clearly identify the blocked steps and provide the corresponding manual instructions. Do not claim that actions you have not performed are complete.'
    ),
  ].join('\n\n')
}
