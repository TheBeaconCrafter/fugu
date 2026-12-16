// Blueprint inputs (docs/features/network.md, "Blueprint inputs"): the form
// Create server renders from spec.inputs, the spin-up `inputs` and
// `variables`, and the input editor of the blueprint screen.

export const INPUT_TYPES = ['string', 'version', 'select', 'bool', 'number']
export const NAME = /^[A-Za-z][A-Za-z0-9_]{0,63}$/
const VERSION = /^[A-Za-z0-9][A-Za-z0-9._+-]{0,99}$/

const asBool = (v) => v === true || v === 'true'

// inputDefault is the value an input takes when the request leaves it out
export function inputDefault(input) {
  const d = input.default
  switch (input.type) {
    case 'bool':
      return d == null ? false : asBool(d)
    case 'number':
      return d == null || d === '' ? 0 : Number(d)
    case 'version':
      return d == null || d === '' ? 'latest' : String(d)
    case 'select':
      return d == null || d === '' ? input.options?.[0] || '' : String(d)
    default:
      return d == null ? '' : String(d)
  }
}

// initialValues fills the form: defaults, then the values a member was spun
// up with (Create another like this), for inputs that still exist
export function initialValues(inputs = [], prefill = {}) {
  const values = {}
  for (const i of inputs) values[i.name] = Object.hasOwn(prefill || {}, i.name) ? coerce(i, prefill[i.name]) : inputDefault(i)
  return values
}

function coerce(input, v) {
  if (input.type === 'bool') return asBool(v)
  if (input.type === 'number') return v === '' || v == null ? 0 : Number(v)
  return v == null ? '' : String(v)
}

// inputError says what is wrong with a value ('' when it is fine): required,
// number, min, max, option, version
export function inputError(input, value) {
  switch (input.type) {
    case 'number': {
      const n = Number(value)
      if (value === '' || value == null || !Number.isFinite(n)) return 'number'
      if (input.min != null && n < input.min) return 'min'
      if (input.max != null && n > input.max) return 'max'
      return ''
    }
    case 'select':
      return (input.options || []).includes(value) ? '' : 'option'
    case 'version': {
      const v = String(value ?? '').trim()
      if (!v || v === 'latest') return ''
      return VERSION.test(v) && !v.includes('..') ? '' : 'version'
    }
    case 'bool':
      return ''
    default:
      return input.required && input.default == null && !String(value ?? '').length ? 'required' : ''
  }
}

export const inputsValid = (inputs = [], values = {}) => inputs.every((i) => !inputError(i, values[i.name]))

// inputsRequest sends the values that differ from the defaults (the plan
// marks the rest as "(default)"); required inputs without a default always go
export function inputsRequest(inputs = [], values = {}) {
  const out = {}
  for (const i of inputs) {
    const v = coerce(i, values[i.name])
    const d = inputDefault(i)
    if (v !== d || (i.required && i.default == null)) out[i.name] = i.type === 'version' && v === '' ? 'latest' : v
  }
  return Object.keys(out).length ? out : undefined
}

// variablesRequest turns the key/value list into `variables`; blank rows are
// dropped, undefined when nothing is left
export function variablesRequest(list = []) {
  const out = {}
  for (const { name, value } of list) if (name?.trim()) out[name.trim()] = value ?? ''
  return Object.keys(out).length ? out : undefined
}

// variablesValid: names match the rule and are unique; values are text
export function variablesValid(list = []) {
  const names = list.map((v) => v.name?.trim()).filter(Boolean)
  return names.every((n) => NAME.test(n)) && new Set(names).size === names.length && !list.some((v) => String(v.value ?? '').includes('${fugu-secret:'))
}

// variablesFrom turns stored variables back into rows
export const variablesFrom = (vars = {}) => Object.entries(vars || {}).map(([name, value]) => ({ name, value }))

// versionSource says which catalog a version input picks from: the
// blueprint's software (versionOf "software" or no hint on a software input)
// or a plugin ("plugin:<source>:<id>")
export function versionSource(input, software) {
  const hint = input.versionOf || ''
  if (hint.startsWith('plugin:')) {
    const [, source, ...id] = hint.split(':')
    return source && id.length ? { kind: 'plugin', source, id: id.join(':') } : null
  }
  if (hint === 'software' && software) return { kind: 'software', type: software }
  return null
}

// catalogId is the id the catalog versions endpoint takes: GitHub
// repositories are written owner:repo there (a path segment)
export const catalogId = (source, id = '') => (source === 'github' ? id.replace('/', ':') : id)

// --- the input editor ---------------------------------------------------------

export const newInput = () => ({ name: '', label: '', type: 'string', default: '', required: false, description: '', options: [], versionOf: '' })

// editableInput turns a stored input into the editor's shape (options as
// text, defaults as strings for the inputs)
export function editableInput(input = {}) {
  return {
    ...newInput(),
    ...input,
    default: input.default == null ? '' : input.type === 'bool' ? asBool(input.default) : String(input.default),
    options: [...(input.options || [])],
    min: input.min ?? '',
    max: input.max ?? ''
  }
}

// cleanInput is what the editor stores: only the fields of its type, typed
// defaults, no empty strings
export function cleanInput(draft) {
  const out = { name: draft.name.trim(), type: draft.type }
  if (draft.label?.trim()) out.label = draft.label.trim()
  if (draft.description?.trim()) out.description = draft.description.trim()
  if (draft.required) out.required = true
  const d = draft.default
  if (draft.type === 'bool') out.default = asBool(d)
  else if (draft.type === 'number') {
    if (d !== '' && d != null) out.default = Number(d)
    if (draft.min !== '' && draft.min != null) out.min = Number(draft.min)
    if (draft.max !== '' && draft.max != null) out.max = Number(draft.max)
  } else if (d !== '' && d != null) out.default = String(d)
  if (draft.type === 'select') out.options = (draft.options || []).map((o) => String(o).trim()).filter(Boolean)
  if (draft.type === 'version' && draft.versionOf?.trim()) out.versionOf = draft.versionOf.trim()
  return out
}

// inputProblem checks one edited input against the others: name, unique,
// options, range, default ('' when fine)
export function inputProblem(input, others = []) {
  if (!NAME.test(input.name || '')) return 'name'
  if (others.some((o) => o.name === input.name)) return 'unique'
  if (input.type === 'select' && !(input.options || []).length) return 'options'
  if (input.type === 'number' && input.min != null && input.max != null && input.min > input.max) return 'range'
  if (input.default != null && inputError(input, input.default)) return 'default'
  return ''
}

// optionsText ↔ options: one per line or comma-separated
export const parseOptions = (text = '') =>
  text
    .split(/[\n,]/)
    .map((s) => s.trim())
    .filter(Boolean)
