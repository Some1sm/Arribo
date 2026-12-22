/** A sortable column header: `aria-sort` on the cell, a button inside it. */
import type { SortState, SortTable } from '../report/rank';

export interface SortHeaderProps {
  table: SortTable;
  column: string;
  label: string;
  sort: SortState;
  onSort: (table: SortTable, column: string) => void;
  class?: string;
}

export function SortHeader(props: SortHeaderProps) {
  const active = () => props.sort.key === props.column;
  return (
    <th class={props.class} scope="col" aria-sort={active() ? (props.sort.asc ? 'ascending' : 'descending') : 'none'}>
      <button type="button" class="observatori-sort-btn" data-sort-table={props.table} data-sort-key={props.column} onClick={() => props.onSort(props.table, props.column)}>
        <span>{props.label}</span>
        <span class={['observatori-sort-arrow', { 'is-active': active() }]} aria-hidden="true">
          {active() ? (props.sort.asc ? '▲' : '▼') : '↕'}
        </span>
      </button>
    </th>
  );
}
