## Parser docs.
class Parser
  LIMIT = 42
  def initialize(name)
    @name = name
  end
  def greet(user)
    if user
      puts "hi #{user}\n"
    else
      return nil
    end
  end
end
