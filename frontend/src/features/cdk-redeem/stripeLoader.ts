/**
 * Singleton lazy loader for Stripe.js keyed by publishable key.
 * Reuses the repository's installed @stripe/stripe-js/pure package.
 */

import type { Stripe } from '@stripe/stripe-js'

const stripeCache = new Map<string, Promise<Stripe | null>>()

export async function getStripeInstance(publishableKey: string): Promise<Stripe | null> {
  const key = publishableKey.trim()
  if (!key) return null

  const existing = stripeCache.get(key)
  if (existing) {
    return existing
  }

  const promise = import('@stripe/stripe-js/pure')
    .then(({ loadStripe }) => loadStripe(key))
    .catch((err) => {
      stripeCache.delete(key)
      throw err
    })

  stripeCache.set(key, promise)
  return promise
}

export function clearStripeCache(): void {
  stripeCache.clear()
}
