import { describe, expect, it } from 'vitest';
import { findNewDeviceIds } from './identity';

describe('findNewDeviceIds', () => {
  it('returns only devices not already known, preserving observation order', () => {
    expect(findNewDeviceIds(['d1', 'd2'], ['d2', 'd3', 'd1', 'd4'])).toEqual(['d3', 'd4']);
  });

  it('treats every observed id as new when nothing has been pinned yet', () => {
    expect(findNewDeviceIds([], ['first', 'second'])).toEqual(['first', 'second']);
  });

  it('does not duplicate repeated ids in a bundle response', () => {
    expect(findNewDeviceIds(['d1'], ['d2', 'd2', 'd1'])).toEqual(['d2']);
  });
});
