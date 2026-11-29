import assert from 'node:assert/strict';
import test from 'node:test';
import { adjacentDuplicateIndex, isWholeNumberInRange } from './simulation-inputs.js';

test('only consecutive stops with the same ID are invalid', () => {
	const a = { id: '1602095548' };
	const b = { id: '3376093590' };
	assert.equal(adjacentDuplicateIndex([a, b, a]), -1);
	assert.equal(adjacentDuplicateIndex([a, b, a, { ...a }]), 2);
	assert.equal(adjacentDuplicateIndex([a, { ...a }, b]), 0);
	assert.equal(adjacentDuplicateIndex([a, { ...a }]), 0);
	assert.equal(adjacentDuplicateIndex([a]), -1);
});

test('convoy inputs accept only integers within the configured bounds', () => {
	for (const value of [1, 4]) assert.equal(isWholeNumberInRange(value, 1, 4), true);
	for (const value of ['', 0, 2.5, 5]) assert.equal(isWholeNumberInRange(value, 1, 4), false);
});
