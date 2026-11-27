import { describe, expect, it } from 'vitest'
import type { Job } from '../types'
import { jobTitle } from '../utils/format'

function job(
  kind: Job['kind'],
  input: Record<string, unknown>,
  pipeline = 'image-sdxl',
): Pick<Job, 'input' | 'pipeline' | 'kind'> {
  return { input, pipeline, kind }
}

describe('jobTitle', () => {
  it('prefers an explicit title', () => {
    expect(jobTitle(job('image', { title: ' 云端城堡 ', prompt: 'a castle' }))).toBe('云端城堡')
  })

  it('uses a normalized prompt for images without a title', () => {
    expect(jobTitle(job('image', { title: '   ', prompt: 'a castle\nin  the clouds' }))).toBe('a castle in the clouds')
  })

  it('truncates long prompts by character', () => {
    const title = jobTitle(job('image', { prompt: '曲'.repeat(60) }))
    expect(title).toBe(`${'曲'.repeat(48)}…`)
    expect(Array.from(title)).toHaveLength(49)
  })

  it('does not use a prompt for audio jobs', () => {
    expect(jobTitle(job('audio', { prompt: 'city lights' }, 'yue2-song'))).toBe('yue2-song')
  })

  it('falls back to the pipeline when there is no title or prompt', () => {
    expect(jobTitle(job('image', {}, 'image-flux'))).toBe('image-flux')
  })
})
