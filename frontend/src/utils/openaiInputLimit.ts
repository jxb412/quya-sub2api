export const DEFAULT_OPENAI_INPUT_TOKENS = 922_000
export const MAX_OPENAI_INPUT_TOKENS = 10_000_000

export function validOpenAIInputLimit(value: unknown): value is number {
  return typeof value === 'number' && Number.isInteger(value) && value > 0 && value <= MAX_OPENAI_INPUT_TOKENS
}
