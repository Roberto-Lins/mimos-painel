# Criado pelo Mimos. Carrega a tua configuração normal do Bash e avisa ao app
# quando um comando começa e termina. Mudanças aqui são sobrescritas.
[ -r /etc/profile ] && . /etc/profile
if [ -r ~/.bash_profile ]; then . ~/.bash_profile
elif [ -r ~/.bash_login ]; then . ~/.bash_login
elif [ -r ~/.profile ]; then . ~/.profile
elif [ -r ~/.bashrc ]; then . ~/.bashrc
fi
__mimos_prompt() {
  local code=$?
  printf '\e]777;mimos;idle;%s;%s\a' "$code" "${PWD//[[:cntrl:]]/}"
  return $code
}
if [[ "$(declare -p PROMPT_COMMAND 2>/dev/null)" == "declare -a"* ]]; then
  PROMPT_COMMAND=(__mimos_prompt "${PROMPT_COMMAND[@]}")
else
  PROMPT_COMMAND="__mimos_prompt${PROMPT_COMMAND:+; $PROMPT_COMMAND}"
fi
PS0='\e]777;mimos;busy\a'"$PS0"
