<script lang="ts">
  let { items = [] }: { items: Item[] } = $props()
  const LIMIT = 10
</script>

{#if items.length > 1}
  {#each items as item, i (item.id)}
    <li class="row {item.kind}" on:click={() => go(i)} {title} {...rest}>{item.name}</li>
  {:else}
    <p>none</p>
  {/each}
{:else if done}
  {@html body}
  {@const next = LIMIT + 1}
{/if}
{#await load() then value}
  {value}
{/await}
{#snippet row(item: Item)}
  <b>{item}</b>
{/snippet}

<style>
  .row { color: red; }
</style>
