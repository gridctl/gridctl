// Text-like inputs belong to the shared primitives. These types stay native.
const EXEMPT_INPUT_TYPES = new Set(['checkbox', 'radio', 'file', 'hidden', 'range', 'color'])

const REPLACEMENT = {
  input: 'Input',
  select: 'Select',
  textarea: 'Textarea',
}

// type="radio", type={"radio"}, and type={`radio`} are statically known.
// An identifier, a conditional, or a template with an expression is not.
function staticString(value) {
  if (!value) return undefined
  if (value.type === 'Literal' && typeof value.value === 'string') return value.value
  if (value.type === 'JSXExpressionContainer') return staticString(value.expression)
  if (
    value.type === 'TemplateLiteral' &&
    value.expressions.length === 0 &&
    value.quasis.length === 1 &&
    typeof value.quasis[0].value.cooked === 'string'
  ) {
    return value.quasis[0].value.cooked
  }
  return undefined
}

function literalType(node) {
  for (const attribute of node.attributes) {
    if (attribute.type !== 'JSXAttribute') continue
    if (attribute.name.type !== 'JSXIdentifier' || attribute.name.name !== 'type') continue
    return staticString(attribute.value)
  }
  return undefined
}

export default {
  meta: {
    type: 'suggestion',
    schema: [],
    messages: {
      raw: 'Raw <{{element}}>. Use {{replacement}} from components/ui (web/src/components/README.md).',
    },
  },
  create(context) {
    return {
      JSXOpeningElement(node) {
        if (node.name.type !== 'JSXIdentifier') return
        const element = node.name.name
        if (!(element in REPLACEMENT)) return
        if (element === 'input' && EXEMPT_INPUT_TYPES.has(literalType(node))) return
        context.report({
          node,
          messageId: 'raw',
          data: { element, replacement: REPLACEMENT[element] },
        })
      },
    }
  },
}
