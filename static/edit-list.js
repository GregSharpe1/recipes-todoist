(function () {
  document.querySelectorAll('[data-edit-list-form]').forEach(function (form) {
    const list = form.querySelector('[data-edit-list]');
    const addRowButton = form.querySelector('.edit-row-add');
    if (!list || !addRowButton) return;

    const inputName = form.dataset.inputName || 'ingredient_text[]';
    const inputLabel = form.dataset.inputLabel || 'Ingredient';

    function addRow() {
      const item = document.createElement('li');
      item.className = 'ingredient-edit-item';
      const row = document.createElement('div');
      row.className = 'ingredient-edit-row';
      const input = document.createElement('input');
      input.type = 'text';
      input.name = inputName;
      input.setAttribute('aria-label', inputLabel);
      const remove = document.createElement('button');
      remove.type = 'button';
      remove.className = 'secondary btn-small edit-row-remove';
      remove.textContent = 'Remove';
      row.append(input, remove);
      item.append(row);
      list.append(item);
      return input;
    }

    function refreshRows() {
      const rows = list.querySelectorAll('.ingredient-edit-item');
      rows.forEach(function (row, index) {
        row.querySelector('input').required = index === 0;
        row.querySelector('.edit-row-remove').disabled = rows.length === 1;
      });
    }

    if (!list.querySelector('.ingredient-edit-item')) addRow();
    refreshRows();

    addRowButton.addEventListener('click', function () {
      const input = addRow();
      refreshRows();
      input.focus();
    });

    list.addEventListener('click', function (event) {
      const remove = event.target.closest('.edit-row-remove');
      if (!remove || remove.disabled) return;
      const row = remove.closest('.ingredient-edit-item');
      const next = row.nextElementSibling || row.previousElementSibling;
      row.remove();
      refreshRows();
      next.querySelector('input').focus();
    });
  });
})();
