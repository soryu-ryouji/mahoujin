import { Avatar, Style, type StyleDefinition } from '@dicebear/core/lite'
import waves from '@dicebear/styles/waves.json'

// 图案封面逻辑取自 YuE2 Studio 的 app/services/coverArt.ts
// （MIT，Copyright (c) 2025-2026 Ilya Timonin / Nerual Dreming）。
// 只用 Studio 的默认样式 waves（DiceBear，CC0 1.0）；新增样式时在这里登记即可。
const PATTERNS = { waves } as const
export type CoverPattern = keyof typeof PATTERNS
export const DEFAULT_COVER_PATTERN: CoverPattern = 'waves'

const styles = new Map<CoverPattern, Style>()
const drawn = new Map<string, string>()

// 音频任务没有真实封面，用 job id 作为 seed 生成固定的图案封面。
// 同一个任务在列表、网格和刷新后都会得到同一张图。
export function coverArt(seed: string, size = 512, pattern: CoverPattern = DEFAULT_COVER_PATTERN): string {
  const key = `${pattern}\u0000${size}\u0000${seed}`
  const known = drawn.get(key)
  if (known) return known
  let style = styles.get(pattern)
  if (!style) {
    style = new Style(PATTERNS[pattern] as unknown as StyleDefinition)
    styles.set(pattern, style)
  }
  const art = new Avatar(style, { seed, size }).toDataUri()
  drawn.set(key, art)
  return art
}
