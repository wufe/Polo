import { IPatchOperation, TConfigurationValue } from '@polo/common/api/configuration';

// A draft is an application as its file writes it (the API's set), changed in the page until it is
// saved: what it does not set, Polo takes from the defaults. Saving sends the differences as a
// JSON Patch, so that what the page did not touch stays in the file as written.

const isObject = (value: unknown): value is Record<string, TConfigurationValue> =>
    typeof value === 'object' && value !== null && !Array.isArray(value);

export const clone = <T>(value: T): T => value === undefined ? value : JSON.parse(JSON.stringify(value));

export const same = (a: unknown, b: unknown) => JSON.stringify(a) === JSON.stringify(b);

/** get is the value at a path of keys (healthcheck.url), undefined when it is not set */
export const get = (value: TConfigurationValue, path: string): TConfigurationValue =>
    path.split('.').reduce((current, key) => isObject(current) ? current[key] : undefined, value);

/** set is a copy of value with the path set (undefined removes it, and the mappings it leaves empty) */
export const set = (value: TConfigurationValue, path: string, item: TConfigurationValue): TConfigurationValue => {
    const keys = path.split('.');
    const root = clone(isObject(value) ? value : {});
    const parents: Record<string, TConfigurationValue>[] = [root];
    let current = root;
    for (const key of keys.slice(0, -1)) {
        if (!isObject(current[key])) {
            if (item === undefined) return root;
            current[key] = {};
        }
        current = current[key];
        parents.push(current);
    }
    const last = keys[keys.length - 1];
    if (item === undefined) {
        delete current[last];
        for (let i = parents.length - 1; i > 0 && Object.keys(parents[i]).length === 0; i--) {
            delete parents[i - 1][keys[i - 1]];
        }
    } else {
        current[last] = item;
    }
    return root;
};

const pointer = (keys: (string | number)[]) =>
    keys.map(key => '/' + String(key).replace(/~/g, '~0').replace(/\//g, '~1')).join('');

/**
 * patch is the JSON Patch from what the file writes to the draft: keys set, changed and removed;
 * a list keeps its items when only some change, else it is written whole
 */
export const patch = (before: TConfigurationValue, after: TConfigurationValue, keys: (string | number)[] = []): IPatchOperation[] => {
    if (same(before, after)) return [];
    if (isObject(before) && isObject(after)) {
        const operations: IPatchOperation[] = [];
        for (const key of Object.keys(before)) {
            if (!(key in after)) operations.push({ op: 'remove', path: pointer([...keys, key]) });
        }
        for (const key of Object.keys(after)) {
            operations.push(...(key in before
                ? patch(before[key], after[key], [...keys, key])
                : [{ op: 'add' as const, path: pointer([...keys, key]), value: after[key] }]));
        }
        return operations;
    }
    if (Array.isArray(before) && Array.isArray(after) && before.length === after.length && keys.length > 0) {
        return after.flatMap((item, i) => patch(before[i], item, [...keys, i]));
    }
    if (after === undefined) return [{ op: 'remove', path: pointer(keys) }];
    return [{ op: before === undefined ? 'add' : 'replace', path: pointer(keys), value: after }];
};

/** changes counts what a draft changes: the keys of the patch */
export const changes = (before: TConfigurationValue, after: TConfigurationValue) => patch(before, after).length;
