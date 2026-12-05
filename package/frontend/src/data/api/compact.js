/** Expand a columns/rows response once, at the data boundary. Column order is set by the server. */
export function expandTable({ columns, rows }) {
  return rows.map((values) => {
    const row = {};
    for (let i = 0; i < columns.length; i++) row[columns[i]] = values[i];
    return row;
  });
}
